package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Transport kinds stored on Record.Kind.
const (
	KindGit      = "git"
	KindZip      = "zip"
	KindManifest = "manifest"
	KindArchive  = "archive"
)

type sourceMode int

const (
	sourceModeLocalDir sourceMode = iota
	sourceModeLocalZip
	sourceModeRemoteZip
	sourceModeManifest
	sourceModeGit
	sourceModeProbeHTTP
)

type sourcePlan struct {
	mode            sourceMode
	localPath       string
	url             string
	subdir          string
	githubOwner     string
	githubRepo      string
	githubTreeParts []string
}

type githubRepoTarget struct {
	owner     string
	repo      string
	treeParts []string
	subdir    string
}

type fetchedSource struct {
	checkout  string
	sourceURL string
	kind      string
	subdir    string
	commit    string
	linked    bool
}

// lookPathGit locates the git binary (tests may replace it to test the GitHub ZIP fallback).
var lookPathGit = func() (string, error) {
	return exec.LookPath("git")
}

func escapeURLPathSegments(p string) string {
	segs := strings.Split(p, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return strings.Join(segs, "/")
}

// githubArchiveURL builds the HTTPS ZIP download URL for a GitHub repository ref (tests may replace it).
var githubArchiveURL = func(owner, repo, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = "HEAD"
	}
	return fmt.Sprintf("https://github.com/%s/%s/archive/%s.zip",
		url.PathEscape(owner), url.PathEscape(repo), escapeURLPathSegments(ref))
}

func isLocalZipFile(path string, info os.FileInfo) bool {
	return info != nil && info.Mode().IsRegular() && strings.HasSuffix(strings.ToLower(path), ".zip")
}

func isManifestURLPath(p string) bool {
	return strings.HasSuffix(strings.TrimSuffix(p, "/"), "/"+NativeManifest) || strings.TrimPrefix(p, "/") == NativeManifest
}

func manifestBaseURL(u *url.URL) string {
	cp := *u
	cp.Fragment = ""
	p := strings.TrimSuffix(cp.Path, "/")
	p = strings.TrimSuffix(p, "/"+NativeManifest)
	if p == NativeManifest {
		p = ""
	}
	cp.Path = strings.TrimSuffix(p, "/")
	cp.RawPath = ""
	return cp.String()
}

func normalizeManifestBaseURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return strings.TrimSuffix(raw, "/")
	}
	return manifestBaseURL(u)
}

func joinURLPath(baseRaw, rel string) (string, error) {
	u, err := url.Parse(baseRaw)
	if err != nil {
		return "", err
	}
	basePath := strings.TrimSuffix(u.Path, "/")
	u.Path = basePath + "/" + strings.TrimPrefix(rel, "/")
	u.RawPath = ""
	u.Fragment = ""
	return u.String(), nil
}

func parseGitHubRepoURL(raw string) (githubRepoTarget, bool, error) {
	candidate := raw
	if strings.HasPrefix(candidate, "github.com/") {
		candidate = "https://" + candidate
	}
	u, parseErr := url.Parse(candidate)
	if parseErr != nil || !strings.EqualFold(u.Hostname(), "github.com") {
		return githubRepoTarget{}, false, nil
	}
	if !strings.EqualFold(u.Scheme, "https") && !strings.EqualFold(u.Scheme, "http") {
		return githubRepoTarget{}, false, nil
	}
	// Direct .zip or manifest paths on github.com are not git repo URLs.
	if strings.HasSuffix(strings.ToLower(u.Path), ".zip") || isManifestURLPath(u.Path) {
		return githubRepoTarget{}, false, nil
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return githubRepoTarget{}, true, fmt.Errorf("%s names no repository", raw)
	}
	target := githubRepoTarget{
		owner: parts[0],
		repo:  strings.TrimSuffix(parts[1], ".git"),
	}
	if len(parts) == 2 {
		return target, true, nil
	}
	if len(parts) >= 4 && parts[2] == "tree" {
		target.treeParts = append([]string(nil), parts[3:]...)
		if len(parts) > 4 {
			target.subdir = strings.Join(parts[4:], "/")
		}
		return target, true, nil
	}
	return githubRepoTarget{}, false, nil
}

func classifySource(source string, fromPerson bool) (sourcePlan, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return sourcePlan{}, errors.New("no plugin source given")
	}
	if !fromPerson && looksLikeLocalSource(source) {
		return sourcePlan{}, errors.New("a plugin is installed here from an https URL, not from a local path on the agent's machine")
	}
	if candidate, ok := resolveLocalCandidate(source); ok && candidate != "" {
		if info, err := os.Stat(candidate); err == nil {
			if !fromPerson {
				return sourcePlan{}, errors.New("a plugin is installed here from an https URL, not from a local path on the agent's machine")
			}
			abs, err := filepath.Abs(candidate)
			if err != nil {
				return sourcePlan{}, err
			}
			if info.IsDir() {
				return sourcePlan{mode: sourceModeLocalDir, localPath: abs}, nil
			}
			if isLocalZipFile(abs, info) {
				return sourcePlan{mode: sourceModeLocalZip, localPath: abs}, nil
			}
		}
	}
	if looksLikeLocalSource(source) {
		return sourcePlan{}, fmt.Errorf("there is no folder or .zip archive at %s", source)
	}
	if strings.HasPrefix(source, "git@") {
		if !fromPerson {
			return sourcePlan{}, errors.New("a plugin is installed here from an https URL")
		}
		return sourcePlan{mode: sourceModeGit, url: source}, nil
	}

	candidate := source
	if strings.HasPrefix(candidate, "github.com/") {
		candidate = "https://" + candidate
	}
	if !strings.Contains(candidate, "://") {
		return sourcePlan{}, fmt.Errorf("%q is neither a local folder/.zip nor a valid URL", source)
	}
	u, err := url.Parse(candidate)
	if err != nil || u.Scheme == "" {
		return sourcePlan{}, fmt.Errorf("invalid plugin source URL %q", source)
	}
	scheme := strings.ToLower(u.Scheme)
	if !fromPerson {
		if scheme != "https" {
			return sourcePlan{}, &ssrfError{msg: "a plugin is installed here from an https URL"}
		}
		if err := validateSSRFURL(u); err != nil {
			return sourcePlan{}, err
		}
	}
	if scheme != "http" && scheme != "https" {
		return sourcePlan{mode: sourceModeGit, url: source}, nil
	}

	if strings.HasSuffix(strings.ToLower(u.Path), ".zip") {
		return sourcePlan{mode: sourceModeRemoteZip, url: candidate}, nil
	}
	if isManifestURLPath(u.Path) {
		return sourcePlan{mode: sourceModeManifest, url: manifestBaseURL(u)}, nil
	}
	if gh, isGH, ghErr := parseGitHubRepoURL(candidate); isGH {
		if ghErr != nil {
			return sourcePlan{}, ghErr
		}
		return sourcePlan{
			mode:            sourceModeGit,
			url:             "https://github.com/" + gh.owner + "/" + gh.repo + ".git",
			subdir:          gh.subdir,
			githubOwner:     gh.owner,
			githubRepo:      gh.repo,
			githubTreeParts: gh.treeParts,
		}, nil
	}
	if strings.HasSuffix(strings.ToLower(u.Path), ".git") {
		return sourcePlan{mode: sourceModeGit, url: candidate}, nil
	}
	return sourcePlan{mode: sourceModeProbeHTTP, url: candidate}, nil
}

func planForExistingRecord(existing Record) (sourcePlan, error) {
	switch existing.Kind {
	case KindArchive:
		return sourcePlan{}, fmt.Errorf("plugin %q was installed from an uploaded archive and has no remote source to update from", existing.Name)
	case KindManifest:
		return sourcePlan{mode: sourceModeManifest, url: normalizeManifestBaseURL(existing.Source)}, nil
	case KindZip:
		if !strings.Contains(existing.Source, "://") {
			info, err := os.Stat(existing.Source)
			if err != nil || !isLocalZipFile(existing.Source, info) {
				return sourcePlan{}, fmt.Errorf("there is no .zip archive at %s", existing.Source)
			}
			return sourcePlan{mode: sourceModeLocalZip, localPath: existing.Source, subdir: existing.Subdir}, nil
		}
		return sourcePlan{mode: sourceModeRemoteZip, url: existing.Source, subdir: existing.Subdir}, nil
	default:
		plan := sourcePlan{mode: sourceModeGit, url: existing.Source, subdir: existing.Subdir}
		if gh, isGH, ghErr := parseGitHubRepoURL(existing.Source); isGH && ghErr == nil {
			plan.githubOwner, plan.githubRepo, plan.githubTreeParts = gh.owner, gh.repo, gh.treeParts
		}
		return plan, nil
	}
}

func fetchPluginSource(ctx context.Context, plan sourcePlan, staging string, fromPerson bool) (fetchedSource, error) {
	switch plan.mode {
	case sourceModeLocalDir:
		return fetchedSource{
			checkout:  plan.localPath,
			sourceURL: plan.localPath,
			linked:    true,
		}, nil

	case sourceModeLocalZip:
		data, err := readBoundedFile(plan.localPath, maxArchiveBytes)
		if err != nil {
			return fetchedSource{}, err
		}
		checkout, err := extractZip(data, filepath.Join(staging, "zip"))
		if err != nil {
			return fetchedSource{}, err
		}
		return fetchedSource{
			checkout:  checkout,
			sourceURL: plan.localPath,
			kind:      KindZip,
			subdir:    plan.subdir,
		}, nil

	case sourceModeRemoteZip:
		client := pluginHTTPClient(fromPerson)
		data, err := fetchRemoteZip(ctx, client, plan.url, fromPerson)
		if err != nil {
			return fetchedSource{}, err
		}
		checkout, err := extractZip(data, filepath.Join(staging, "zip"))
		if err != nil {
			return fetchedSource{}, err
		}
		return fetchedSource{
			checkout:  checkout,
			sourceURL: plan.url,
			kind:      KindZip,
			subdir:    plan.subdir,
		}, nil

	case sourceModeManifest:
		client := pluginHTTPClient(fromPerson)
		manifestURL, err := joinURLPath(plan.url, NativeManifest)
		if err != nil {
			return fetchedSource{}, err
		}
		rawManifest, status, _, err := fetchHTTPBytes(ctx, client, manifestURL, maxManifestBytes, fromPerson)
		if err != nil {
			return fetchedSource{}, err
		}
		if status != http.StatusOK {
			return fetchedSource{}, fmt.Errorf("fetch %s: HTTP %d", manifestURL, status)
		}
		checkout := filepath.Join(staging, "manifest")
		if err := downloadManifestTree(ctx, client, plan.url, rawManifest, checkout, fromPerson); err != nil {
			return fetchedSource{}, err
		}
		return fetchedSource{
			checkout:  checkout,
			sourceURL: plan.url,
			kind:      KindManifest,
		}, nil

	case sourceModeGit:
		return fetchGitOrGitHubFallback(ctx, plan, staging, fromPerson)

	case sourceModeProbeHTTP:
		return probeAndFetchHTTP(ctx, plan, staging, fromPerson)

	default:
		return fetchedSource{}, errors.New("unsupported plugin source")
	}
}

func fetchGitOrGitHubFallback(ctx context.Context, plan sourcePlan, staging string, fromPerson bool) (fetchedSource, error) {
	if plan.githubOwner != "" {
		if _, err := lookPathGit(); err != nil {
			return fetchGitHubArchiveFallback(ctx, plan, staging, fromPerson)
		}
	}
	checkout := filepath.Join(staging, "repo")
	clone := clonePreview
	if fromPerson {
		clone = clonePerson
	} else {
		if err := validateSSRFTarget(ctx, plan.url); err != nil {
			return fetchedSource{}, err
		}
	}
	if err := clone(ctx, plan.url, checkout); err != nil {
		return fetchedSource{}, err
	}
	commit, err := gitOutput(ctx, checkout, "rev-parse", "HEAD")
	if err != nil {
		return fetchedSource{}, err
	}
	return fetchedSource{
		checkout:  checkout,
		sourceURL: plan.url,
		kind:      KindGit,
		subdir:    plan.subdir,
		commit:    commit,
	}, nil
}

const maxGitHubTreeFallbackSegments = 16

func fetchGitHubArchiveFallback(ctx context.Context, plan sourcePlan, staging string, fromPerson bool) (fetchedSource, error) {
	client := pluginHTTPClient(fromPerson)
	parts := plan.githubTreeParts
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return fetchedSource{}, fmt.Errorf("invalid GitHub /tree/ path segment %q", seg)
		}
	}

	var archiveURL string
	var subdir string
	var data []byte

	switch len(parts) {
	case 0:
		archiveURL = githubArchiveURL(plan.githubOwner, plan.githubRepo, "")
		subdir = plan.subdir
		var err error
		data, err = fetchRemoteZip(ctx, client, archiveURL, fromPerson)
		if err != nil {
			if isSSRFError(err) {
				return fetchedSource{}, err
			}
			return fetchedSource{}, fmt.Errorf("git is not installed and GitHub archive fallback failed: %w", err)
		}
	case 1:
		archiveURL = githubArchiveURL(plan.githubOwner, plan.githubRepo, parts[0])
		subdir = ""
		var err error
		data, err = fetchRemoteZip(ctx, client, archiveURL, fromPerson)
		if err != nil {
			if isSSRFError(err) {
				return fetchedSource{}, err
			}
			return fetchedSource{}, fmt.Errorf("git is not installed and GitHub archive fallback failed: %w", err)
		}
	default:
		if len(parts) > maxGitHubTreeFallbackSegments {
			return fetchedSource{}, fmt.Errorf("git is not installed and GitHub /tree/ path %q has too many segments to resolve the revision safely; install git or provide a direct .zip archive URL", strings.Join(parts, "/"))
		}
		var matchedRef string
		for i := 1; i <= len(parts); i++ {
			candRef := strings.Join(parts[:i], "/")
			candSubdir := strings.Join(parts[i:], "/")
			candURL := githubArchiveURL(plan.githubOwner, plan.githubRepo, candRef)
			if matchedRef == "" {
				candData, status, _, err := fetchHTTPBytes(ctx, client, candURL, maxArchiveBytes, fromPerson)
				if err != nil {
					if isSSRFError(err) {
						return fetchedSource{}, err
					}
					return fetchedSource{}, fmt.Errorf("git is not installed and GitHub archive fallback failed: %w", err)
				}
				if status == http.StatusNotFound {
					continue
				}
				if status != http.StatusOK {
					return fetchedSource{}, fmt.Errorf("git is not installed and GitHub archive fallback failed: fetch %s: HTTP %d", candURL, status)
				}
				matchedRef = candRef
				archiveURL = candURL
				subdir = candSubdir
				data = candData
				continue
			}
			exists, err := probeRemoteExists(ctx, client, candURL, fromPerson)
			if err != nil {
				if isSSRFError(err) {
					return fetchedSource{}, err
				}
				return fetchedSource{}, fmt.Errorf("git is not installed and GitHub archive fallback failed while checking ref %q: %w", candRef, err)
			}
			if exists {
				return fetchedSource{}, fmt.Errorf("git is not installed and cannot unambiguously determine where the GitHub ref ends in %q (both %q and %q exist); install git or provide a direct .zip archive URL", strings.Join(parts, "/"), matchedRef, candRef)
			}
		}
		if matchedRef == "" {
			return fetchedSource{}, fmt.Errorf("git is not installed and GitHub archive fallback failed: no matching ref found for %q", strings.Join(parts, "/"))
		}
	}

	checkout, extractErr := extractZip(data, filepath.Join(staging, "zip"))
	if extractErr != nil {
		return fetchedSource{}, extractErr
	}
	return fetchedSource{
		checkout:  checkout,
		sourceURL: archiveURL,
		kind:      KindZip,
		subdir:    subdir,
	}, nil
}

func probeRemoteExists(ctx context.Context, client *http.Client, rawURL string, fromPerson bool) (bool, error) {
	req, err := newPluginHTTPRequest(ctx, rawURL, fromPerson)
	if err != nil {
		return false, err
	}
	req.Header.Set("Range", "bytes=0-0")
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, fmt.Errorf("fetch %s: HTTP %d", rawURL, resp.StatusCode)
	}
}

func probeAndFetchHTTP(ctx context.Context, plan sourcePlan, staging string, fromPerson bool) (fetchedSource, error) {
	client := pluginHTTPClient(fromPerson)

	// 1. Check if the URL directly serves a ZIP archive (Content-Type or PK\x03\x04 magic bytes).
	zipData, isZip, err := probeDirectZip(ctx, client, plan.url, fromPerson)
	if err != nil {
		if isSSRFError(err) {
			return fetchedSource{}, err
		}
		if isZip {
			return fetchedSource{}, err
		}
	} else if isZip {
		checkout, err := extractZip(zipData, filepath.Join(staging, "zip"))
		if err != nil {
			return fetchedSource{}, err
		}
		return fetchedSource{
			checkout:  checkout,
			sourceURL: plan.url,
			kind:      KindZip,
		}, nil
	}

	// 2. Check if <base>/.morph-plugin/plugin.json serves a valid JSON manifest.
	base := normalizeManifestBaseURL(plan.url)
	manifestURL, err := joinURLPath(base, NativeManifest)
	if err != nil {
		return fetchedSource{}, err
	}
	rawManifest, status, contentType, err := fetchHTTPBytes(ctx, client, manifestURL, maxManifestBytes, fromPerson)
	if err != nil {
		if isSSRFError(err) {
			return fetchedSource{}, err
		}
	} else if status == http.StatusOK {
		trimmed := bytes.TrimSpace(rawManifest)
		if len(trimmed) > 0 && trimmed[0] == '{' {
			var probe manifest
			if jsonErr := json.Unmarshal(trimmed, &probe); jsonErr == nil {
				checkout := filepath.Join(staging, "manifest")
				if err := downloadManifestTree(ctx, client, base, rawManifest, checkout, fromPerson); err != nil {
					return fetchedSource{}, err
				}
				return fetchedSource{
					checkout:  checkout,
					sourceURL: base,
					kind:      KindManifest,
				}, nil
			} else if isJSONContentType(contentType) {
				return fetchedSource{}, fmt.Errorf("%s: %w", NativeManifest, jsonErr)
			}
		} else if isJSONContentType(contentType) {
			return fetchedSource{}, fmt.Errorf("%s: invalid JSON manifest", NativeManifest)
		}
	}

	// 3. Fall back to git clone.
	return fetchGitOrGitHubFallback(ctx, sourcePlan{mode: sourceModeGit, url: plan.url, subdir: plan.subdir}, staging, fromPerson)
}

func probeDirectZip(ctx context.Context, client *http.Client, rawURL string, fromPerson bool) ([]byte, bool, error) {
	req, err := newPluginHTTPRequest(ctx, rawURL, fromPerson)
	if err != nil {
		return nil, false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false, nil
	}
	var head [4]byte
	n, err := io.ReadFull(resp.Body, head[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, false, err
	}
	matched := isZipContentType(resp.Header.Get("Content-Type")) || (n == len(zipMagic) && bytes.Equal(head[:n], zipMagic))
	if !matched {
		return nil, false, nil
	}
	rest, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxArchiveBytes-n)+1))
	if err != nil {
		return nil, true, err
	}
	if n+len(rest) > maxArchiveBytes {
		return nil, true, fmt.Errorf("zip archive exceeds maximum size of %d MiB", maxArchiveBytes>>20)
	}
	out := make([]byte, 0, n+len(rest))
	out = append(out, head[:n]...)
	out = append(out, rest...)
	return out, true, nil
}

func fetchRemoteZip(ctx context.Context, client *http.Client, rawURL string, fromPerson bool) ([]byte, error) {
	data, status, _, err := fetchHTTPBytes(ctx, client, rawURL, maxArchiveBytes, fromPerson)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: HTTP %d", rawURL, status)
	}
	return data, nil
}

func fetchHTTPBytes(ctx context.Context, client *http.Client, rawURL string, limit int64, fromPerson bool) ([]byte, int, string, error) {
	req, err := newPluginHTTPRequest(ctx, rawURL, fromPerson)
	if err != nil {
		return nil, 0, "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, resp.Header.Get("Content-Type"), nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, resp.StatusCode, resp.Header.Get("Content-Type"), err
	}
	if int64(len(data)) > limit {
		return nil, resp.StatusCode, resp.Header.Get("Content-Type"), fmt.Errorf("response from %s exceeds maximum size of %d MiB", rawURL, limit>>20)
	}
	return data, resp.StatusCode, resp.Header.Get("Content-Type"), nil
}

func newPluginHTTPRequest(ctx context.Context, rawURL string, fromPerson bool) (*http.Request, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if !fromPerson {
		if err := validateSSRFURL(u); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mistermorph-plugins/1")
	return req, nil
}

func downloadManifestTree(ctx context.Context, client *http.Client, baseURL string, manifestData []byte, destDir string, fromPerson bool) error {
	var m manifest
	if err := json.Unmarshal(manifestData, &m); err != nil {
		return fmt.Errorf("%s: %w", NativeManifest, err)
	}
	m.file, m.native = NativeManifest, true

	files, hasFiles, err := parseManifestFiles(m)
	if err != nil {
		return err
	}
	if !hasFiles || len(files) == 0 {
		return errors.New("HTTP-hosted plugin directories must declare a non-empty \"files\" array in .morph-plugin/plugin.json, or be distributed as a .zip archive or git repository")
	}

	manifestListed := false
	for _, rel := range files {
		if rel == NativeManifest {
			manifestListed = true
			break
		}
	}
	totalEntries := len(files)
	if !manifestListed {
		totalEntries++
	}
	if totalEntries > maxArchiveEntries {
		return fmt.Errorf("plugin manifest lists %d files (maximum %d)", totalEntries, maxArchiveEntries)
	}

	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return err
	}

	var totalBytes int64
	if int64(len(manifestData)) > maxExtractedBytes {
		return fmt.Errorf("plugin files exceed maximum size of %d MiB", maxExtractedBytes>>20)
	}
	if err := writeStagedFile(destDir, NativeManifest, manifestData, 0o600); err != nil {
		return err
	}
	totalBytes += int64(len(manifestData))

	for _, rel := range files {
		if rel == NativeManifest {
			continue
		}
		fileURL, err := joinURLPath(baseURL, rel)
		if err != nil {
			return err
		}
		remaining := maxExtractedBytes - totalBytes
		if remaining < 0 {
			return fmt.Errorf("plugin files exceed maximum size of %d MiB", maxExtractedBytes>>20)
		}
		data, status, _, err := fetchHTTPBytes(ctx, client, fileURL, remaining, fromPerson)
		if err != nil {
			return fmt.Errorf("fetch %s: %w", rel, err)
		}
		if status != http.StatusOK {
			return fmt.Errorf("fetch %s: HTTP %d", rel, status)
		}
		totalBytes += int64(len(data))
		if totalBytes > maxExtractedBytes {
			return fmt.Errorf("plugin files exceed maximum size of %d MiB", maxExtractedBytes>>20)
		}
		perm := os.FileMode(0o600)
		if strings.HasSuffix(strings.ToLower(rel), ".sh") {
			perm = 0o700
		}
		if err := writeStagedFile(destDir, rel, data, perm); err != nil {
			return err
		}
	}
	return nil
}

func writeStagedFile(root, rel string, data []byte, perm os.FileMode) error {
	target, ok := insideRootExact(root, rel)
	if !ok {
		return fmt.Errorf("file %q escapes staging root", rel)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(target, data, perm); err != nil {
		return err
	}
	return os.Chmod(target, perm)
}

func readBoundedFile(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("zip archive exceeds maximum size of %d MiB", maxBytes>>20)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("zip archive exceeds maximum size of %d MiB", maxBytes>>20)
	}
	return data, nil
}

func isZipContentType(raw string) bool {
	mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(raw))
	if err != nil {
		mediaType = strings.TrimSpace(strings.Split(raw, ";")[0])
	}
	mediaType = strings.ToLower(mediaType)
	return mediaType == "application/zip" || mediaType == "application/x-zip-compressed"
}

func isJSONContentType(raw string) bool {
	mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(raw))
	if err != nil {
		mediaType = strings.TrimSpace(strings.Split(raw, ";")[0])
	}
	mediaType = strings.ToLower(mediaType)
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}
