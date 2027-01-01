package plugins

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/internal/secref"
)

const (
	maxChannelScriptBytes = 1 << 20
	maxChannelIconBytes   = 64 << 10
	defaultMaxTextLength  = 4000
	defaultMaxFileBytes   = int64(20 << 20)
	defaultStreamInterval = 400
)

var (
	channelIDRE       = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	channelProtocolRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
)

var disallowedSVGElements = map[string]bool{
	"script":           true,
	"foreignobject":    true,
	"iframe":           true,
	"frame":            true,
	"frameset":         true,
	"object":           true,
	"embed":            true,
	"applet":           true,
	"handler":          true,
	"listener":         true,
	"set":              true,
	"animate":          true,
	"animatemotion":    true,
	"animatetransform": true,
	"animatecolor":     true,
	"audio":            true,
	"video":            true,
	"meta":             true,
	"link":             true,
	"base":             true,
}

// Channel capabilities a JS channel plugin may declare in .morph-plugin/plugin.json.
const (
	ChannelCapDM        = "dm"
	ChannelCapGroup     = "group"
	ChannelCapFiles     = "files"
	ChannelCapTyping    = "typing"
	ChannelCapEdit      = "edit"
	ChannelCapDelete    = "delete"
	ChannelCapStream    = "stream"
	ChannelCapReactions = "reactions"
	ChannelCapApprovals = "approvals"
	ChannelCapMentions  = "mentions"
	ChannelCapPosts     = "posts"
	// ChannelCapPhotos and ChannelCapVoice let sendFile send a file as a photo or as a voice
	// message (SendFileRequest.as); ChannelCapQuestions is questions with a button for each choice.
	ChannelCapPhotos    = "photos"
	ChannelCapVoice     = "voice"
	ChannelCapQuestions = "questions"
	ChannelCapWebhook   = "webhook"
)

var validChannelCapabilities = map[string]bool{
	ChannelCapDM:        true,
	ChannelCapGroup:     true,
	ChannelCapFiles:     true,
	ChannelCapTyping:    true,
	ChannelCapEdit:      true,
	ChannelCapDelete:    true,
	ChannelCapStream:    true,
	ChannelCapReactions: true,
	ChannelCapApprovals: true,
	ChannelCapMentions:  true,
	ChannelCapPosts:     true,
	ChannelCapPhotos:    true,
	ChannelCapVoice:     true,
	ChannelCapQuestions: true,
	ChannelCapWebhook:   true,
}

// reservedBuiltInChannelIDs are the channels the host runs itself. No plugin a person installs
// may declare one. "wecom" is declared by the built-in channel-wecom plugin alone, which is the
// WeCom host's transport (hostManagedChannelIDs).
var reservedBuiltInChannelIDs = map[string]bool{
	"console":   true,
	"wecom":     true,
	"agentlink": true,
}

// hostManagedChannelIDs are the reserved channels a built-in plugin provides the transport of.
// Such a channel is run by its own host (internal/wecom for "wecom"), which decides who is
// served; the generic plugin channel runtime never runs it.
var hostManagedChannelIDs = map[string]bool{
	"wecom": true,
}

var reservedBuiltInProtocols = map[string]bool{
	"wecom":      true,
	"wecom_user": true,
	"mm":         true,
}

// ValidChannelID reports whether id is a valid non-reserved plugin channel identifier.
func ValidChannelID(id string) bool {
	id = strings.TrimSpace(id)
	return channelIDRE.MatchString(id) && !reservedBuiltInChannelIDs[id]
}

// ChannelSpec describes a JavaScript channel adapter shipped in a native .morph-plugin/plugin.json.
type ChannelSpec struct {
	ID                  string   `json:"id"`
	Title               string   `json:"title,omitempty"`
	Entry               string   `json:"entry"`
	EntryFile           string   `json:"-"`
	Icon                string   `json:"icon,omitempty"`
	IconDataURL         string   `json:"icon_data_url,omitempty"`
	ContactProtocols    []string `json:"contact_protocols"`
	MaxTextLength       int      `json:"max_text_length,omitempty"`
	MaxFileBytes        int64    `json:"max_file_bytes,omitempty"`
	StreamMinIntervalMS int      `json:"stream_min_interval_ms,omitempty"`
	GroupTriggerDefault string   `json:"group_trigger_default,omitempty"`
	// HostManaged says the channel is run by a host of its own (WeCom's), which the plugin is only
	// the transport of: the generic plugin channel runtime refuses it, it has no settings of its
	// own, and Settings shows the host's entry for it and no other.
	HostManaged  bool     `json:"-"`
	Capabilities []string `json:"capabilities,omitempty"`
	// Login says the channel is signed in to interactively (channel_login.go); nil when it is not.
	Login *ChannelLoginSpec `json:"login,omitempty"`
}

// Ways a channel's interactive sign-in shows itself.
const (
	ChannelLoginModeQR   = "qr"
	ChannelLoginModeCode = "code"
)

const (
	maxChannelLoginTitleChars       = 80
	maxChannelLoginDescriptionChars = 400
)

// ChannelLoginSpec is the `login` object of a manifest's channel: the channel's module exports
// loginStart and loginPoll, and Settings and `morph plugins login` run them to sign the channel in.
type ChannelLoginSpec struct {
	// Mode is "qr" (a QR code drawn from the text loginStart gives) or "code" (a link and a code).
	Mode string `json:"mode"`
	// AccountKey names the `string` config field that holds the signed-in account's name.
	AccountKey string `json:"account_key,omitempty"`
	// SecretKey names the `secret` config field whose being set means the channel is signed in.
	SecretKey   string `json:"secret_key,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

// parseManifestChannelLogin reads the `login` object of a channel against the plugin's settings.
func parseManifestChannelLogin(manifestFile string, raw json.RawMessage, config []ConfigField) (*ChannelLoginSpec, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}
	// The schema says an object: a channel without a sign-in leaves `login` out. null is refused
	// like any other value that is not one (json.Unmarshal would take it for an empty object).
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("%s: channel.login must be an object", manifestFile)
	}
	var in struct {
		Mode        string `json:"mode"`
		AccountKey  string `json:"account_key"`
		SecretKey   string `json:"secret_key"`
		Title       string `json:"title"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(trimmed, &in); err != nil {
		return nil, fmt.Errorf("%s: channel.login must be an object: %w", manifestFile, err)
	}
	spec := &ChannelLoginSpec{
		Mode:        strings.ToLower(strings.TrimSpace(in.Mode)),
		AccountKey:  strings.TrimSpace(in.AccountKey),
		SecretKey:   strings.TrimSpace(in.SecretKey),
		Title:       strings.TrimSpace(in.Title),
		Description: strings.TrimSpace(in.Description),
	}
	switch spec.Mode {
	case ChannelLoginModeQR, ChannelLoginModeCode:
	case "":
		return nil, fmt.Errorf("%s: channel.login.mode is required (qr or code)", manifestFile)
	default:
		return nil, fmt.Errorf("%s: channel.login.mode %q must be qr or code", manifestFile, in.Mode)
	}
	fieldType := func(key string) (string, bool) {
		for _, field := range config {
			if field.Key == key {
				return field.Type, true
			}
		}
		return "", false
	}
	if spec.AccountKey != "" {
		kind, ok := fieldType(spec.AccountKey)
		if !ok || kind != ConfigTypeString {
			return nil, fmt.Errorf("%s: channel.login.account_key %q is not a `string` field of this plugin's config", manifestFile, spec.AccountKey)
		}
	}
	if spec.SecretKey != "" {
		kind, ok := fieldType(spec.SecretKey)
		if !ok || kind != ConfigTypeSecret {
			return nil, fmt.Errorf("%s: channel.login.secret_key %q is not a `secret` field of this plugin's config", manifestFile, spec.SecretKey)
		}
	}
	if utf8.RuneCountInString(spec.Title) > maxChannelLoginTitleChars {
		return nil, fmt.Errorf("%s: channel.login.title is longer than %d characters", manifestFile, maxChannelLoginTitleChars)
	}
	if utf8.RuneCountInString(spec.Description) > maxChannelLoginDescriptionChars {
		return nil, fmt.Errorf("%s: channel.login.description is longer than %d characters", manifestFile, maxChannelLoginDescriptionChars)
	}
	return spec, nil
}

// HasCapability reports whether the channel declares cap.
func (c *ChannelSpec) HasCapability(cap string) bool {
	if c == nil {
		return false
	}
	for _, item := range c.Capabilities {
		if item == cap {
			return true
		}
	}
	return false
}

// title is the plugin's title, which the channel is shown under; without one, its ID is. config
// are the plugin's settings, which the channel's `login` names its fields from.
//
// builtin says the plugin is one of the program's own, which alone may declare a channel the host
// manages (hostManagedChannelIDs) and its contact prefixes.
func parseManifestChannel(root, manifestFile string, raw json.RawMessage, title string, config []ConfigField, builtin bool) (*ChannelSpec, []string, error) {
	var in struct {
		ID                  string          `json:"id"`
		Entry               string          `json:"entry"`
		Icon                string          `json:"icon"`
		ContactPrefixes     []string        `json:"contact_prefixes"`
		MaxTextLength       int             `json:"max_text_length"`
		MaxFileBytes        int64           `json:"max_file_bytes"`
		StreamMinIntervalMS int             `json:"stream_min_interval_ms"`
		GroupTriggerDefault string          `json:"group_trigger_default"`
		Capabilities        []string        `json:"capabilities"`
		Login               json.RawMessage `json:"login"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, nil, fmt.Errorf("%s: channel must be an object: %w", manifestFile, err)
	}
	id := strings.TrimSpace(in.ID)
	if !channelIDRE.MatchString(id) {
		return nil, nil, fmt.Errorf("%s: channel.id %q must be 1-32 lower-case letters, digits or '_'", manifestFile, in.ID)
	}
	hostManaged := builtin && hostManagedChannelIDs[id]
	if reservedBuiltInChannelIDs[id] && !hostManaged {
		return nil, nil, fmt.Errorf("%s: channel.id %q is reserved by a built-in channel", manifestFile, id)
	}

	entryRel, err := validateManifestFilePath(strings.TrimSpace(in.Entry))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: channel.entry: %w", manifestFile, err)
	}
	ext := strings.ToLower(path.Ext(entryRel))
	if ext != ".js" && ext != ".mjs" {
		return nil, nil, fmt.Errorf("%s: channel.entry %q must be a .js or .mjs module", manifestFile, entryRel)
	}
	entryAbs, ok := insideRootExact(root, entryRel)
	if !ok {
		return nil, nil, fmt.Errorf("%s: channel.entry %q escapes plugin root", manifestFile, entryRel)
	}
	info, err := os.Stat(entryAbs)
	if err != nil || info.IsDir() {
		return nil, nil, fmt.Errorf("%s: channel.entry %q does not exist", manifestFile, entryRel)
	}
	if info.Size() > maxChannelScriptBytes {
		return nil, nil, fmt.Errorf("%s: channel.entry %q exceeds %d bytes", manifestFile, entryRel, maxChannelScriptBytes)
	}
	data, err := os.ReadFile(entryAbs)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: channel.entry %q: %w", manifestFile, entryRel, err)
	}
	if !utf8.Valid(data) {
		return nil, nil, fmt.Errorf("%s: channel.entry %q is not valid UTF-8", manifestFile, entryRel)
	}

	usedFiles := []string{entryAbs}
	var iconRel, iconDataURL string
	if rawIcon := strings.TrimSpace(in.Icon); rawIcon != "" {
		rel, iconErr := validateManifestFilePath(rawIcon)
		if iconErr != nil {
			return nil, nil, fmt.Errorf("%s: channel.icon: %w", manifestFile, iconErr)
		}
		dataURL, iconAbs, iconErr := readChannelIconDataURL(root, manifestFile, rel)
		if iconErr != nil {
			return nil, nil, iconErr
		}
		iconRel = rel
		iconDataURL = dataURL
		usedFiles = append(usedFiles, iconAbs)
	}

	rawProtos := append([]string(nil), in.ContactPrefixes...)
	if len(rawProtos) == 0 {
		rawProtos = []string{id}
	}
	var protocols []string
	seenProto := map[string]bool{}
	for _, p := range rawProtos {
		clean := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(p)), ":")
		if !channelProtocolRE.MatchString(clean) {
			return nil, nil, fmt.Errorf("%s: channel contact prefix %q must be 1-32 lower-case letters, digits or '_'", manifestFile, p)
		}
		// A host-managed channel's own prefixes are its ID and <id>_user, and no other reserved one.
		if reservedBuiltInProtocols[clean] && !(hostManaged && (clean == id || clean == id+"_user")) {
			return nil, nil, fmt.Errorf("%s: channel contact prefix %q is reserved by a built-in channel", manifestFile, clean)
		}
		if !seenProto[clean] {
			seenProto[clean] = true
			protocols = append(protocols, clean)
		}
	}

	var caps []string
	seenCap := map[string]bool{}
	for _, c := range in.Capabilities {
		clean := strings.ToLower(strings.TrimSpace(c))
		if !validChannelCapabilities[clean] {
			return nil, nil, fmt.Errorf("%s: unknown channel capability %q", manifestFile, c)
		}
		if !seenCap[clean] {
			seenCap[clean] = true
			caps = append(caps, clean)
		}
	}

	maxText := in.MaxTextLength
	if maxText <= 0 {
		maxText = defaultMaxTextLength
	}
	maxFile := in.MaxFileBytes
	if maxFile <= 0 {
		maxFile = defaultMaxFileBytes
	}
	streamInterval := in.StreamMinIntervalMS
	if streamInterval <= 0 {
		streamInterval = defaultStreamInterval
	}
	triggerDefault := strings.ToLower(strings.TrimSpace(in.GroupTriggerDefault))
	switch triggerDefault {
	case "":
		triggerDefault = "strict"
	case "strict", "smart", "talkative":
	default:
		return nil, nil, fmt.Errorf("%s: channel.group_trigger_default %q must be strict, smart or talkative", manifestFile, in.GroupTriggerDefault)
	}

	login, err := parseManifestChannelLogin(manifestFile, in.Login, config)
	if err != nil {
		return nil, nil, err
	}

	if title = strings.TrimSpace(title); title == "" {
		title = id
	}
	return &ChannelSpec{
		Login:               login,
		HostManaged:         hostManaged,
		ID:                  id,
		Title:               title,
		Entry:               entryRel,
		EntryFile:           entryAbs,
		Icon:                iconRel,
		IconDataURL:         iconDataURL,
		ContactProtocols:    protocols,
		MaxTextLength:       maxText,
		MaxFileBytes:        maxFile,
		StreamMinIntervalMS: streamInterval,
		GroupTriggerDefault: triggerDefault,
		Capabilities:        caps,
	}, usedFiles, nil
}

func readChannelIconDataURL(root, manifestFile, iconRel string) (string, string, error) {
	var mimeType string
	switch strings.ToLower(path.Ext(iconRel)) {
	case ".svg":
		mimeType = "image/svg+xml"
	case ".png":
		mimeType = "image/png"
	case ".webp":
		mimeType = "image/webp"
	default:
		return "", "", fmt.Errorf("%s: channel.icon %q must be an .svg, .png or .webp file", manifestFile, iconRel)
	}
	iconAbs, ok := insideRootExact(root, iconRel)
	if !ok {
		return "", "", fmt.Errorf("%s: channel.icon %q escapes plugin root", manifestFile, iconRel)
	}
	info, err := os.Stat(iconAbs)
	if err != nil || info.IsDir() {
		return "", "", fmt.Errorf("%s: channel.icon %q does not exist", manifestFile, iconRel)
	}
	if info.Size() <= 0 || info.Size() > maxChannelIconBytes {
		return "", "", fmt.Errorf("%s: channel.icon %q must be between 1 and %d bytes", manifestFile, iconRel, maxChannelIconBytes)
	}
	raw, err := os.ReadFile(iconAbs)
	if err != nil {
		return "", "", fmt.Errorf("%s: channel.icon %q: %w", manifestFile, iconRel, err)
	}
	if mimeType == "image/svg+xml" {
		if err := validateSVGIcon(raw); err != nil {
			return "", "", fmt.Errorf("%s: channel.icon %q %w", manifestFile, iconRel, err)
		}
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(raw), iconAbs, nil
}

func compactLowerASCII(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

func hasDisallowedActiveURI(s string) bool {
	compact := compactLowerASCII(s)
	return strings.Contains(compact, "javascript:") ||
		strings.Contains(compact, "vbscript:") ||
		strings.Contains(compact, "data:text/html") ||
		strings.Contains(compact, "data:image/svg")
}

func hasDisallowedActiveCSS(s string) bool {
	compact := compactLowerASCII(s)
	return strings.Contains(compact, "expression(") ||
		strings.Contains(compact, "@import") ||
		strings.Contains(compact, "behavior:")
}

func validateSVGIcon(raw []byte) error {
	if !utf8.Valid(raw) {
		return errors.New("is not valid UTF-8")
	}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = true

	seenRoot := false
	inStyle := 0
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("is not valid XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			return errors.New("contains disallowed active SVG content")
		case xml.ProcInst:
			if !strings.EqualFold(strings.TrimSpace(t.Target), "xml") {
				return errors.New("contains disallowed active SVG content")
			}
		case xml.StartElement:
			local := strings.ToLower(strings.TrimSpace(t.Name.Local))
			if !seenRoot {
				if local != "svg" {
					return errors.New("does not contain an <svg> root")
				}
				seenRoot = true
			}
			if disallowedSVGElements[local] {
				return errors.New("contains disallowed active SVG content")
			}
			if local == "style" {
				inStyle++
			}
			for _, attr := range t.Attr {
				attrLocal := strings.ToLower(strings.TrimSpace(attr.Name.Local))
				if len(attrLocal) > 2 && strings.HasPrefix(attrLocal, "on") {
					return errors.New("contains disallowed active SVG content")
				}
				if hasDisallowedActiveURI(attr.Value) {
					return errors.New("contains disallowed active SVG content")
				}
				if attrLocal == "style" && hasDisallowedActiveCSS(attr.Value) {
					return errors.New("contains disallowed active SVG content")
				}
			}
		case xml.EndElement:
			if strings.EqualFold(strings.TrimSpace(t.Name.Local), "style") && inStyle > 0 {
				inStyle--
			}
		case xml.CharData:
			if inStyle > 0 && (hasDisallowedActiveURI(string(t)) || hasDisallowedActiveCSS(string(t))) {
				return errors.New("contains disallowed active SVG content")
			}
		}
	}
	if !seenRoot {
		return errors.New("does not contain an <svg> root")
	}
	return nil
}

// StoredConfig is what the owner has saved for the plugin called name, by setting key: the values
// as they are stored, with those named in secretKeys resolved from their references. A setting
// that is unset, or saved empty, is left out. The plugin does not have to be loaded, or enabled.
func (s *Store) StoredConfig(ctx context.Context, name string, secretKeys ...string) (map[string]any, error) {
	out := map[string]any{}
	if s == nil {
		return out, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	canon, builtin := canonicalBuiltinName(name)
	if builtin {
		name = canon
	}
	stored, _ := s.readStoredConfigFor(name, builtin)
	secret := map[string]bool{}
	for _, key := range secretKeys {
		secret[key] = true
	}
	var resolver *secref.Resolver
	for key, raw := range stored.Values {
		if raw == nil {
			continue
		}
		str, isString := raw.(string)
		if isString && strings.TrimSpace(str) == "" {
			continue
		}
		if !secret[key] {
			out[key] = raw
			continue
		}
		if !isString {
			continue
		}
		if resolver == nil {
			resolver = secref.NewResolver(s.effectiveSecretSource())
		}
		res, err := resolver.ResolveString(ctx, strings.TrimSpace(str), secref.Options{EnvMissing: secref.EnvMissingWarn})
		if err != nil {
			return nil, fmt.Errorf("resolve secret %q: %w", key, err)
		}
		if value := strings.TrimSpace(res.Value); value != "" {
			out[key] = value
		}
	}
	return out, nil
}

// ResolveRuntimeConfig returns p's effective runtime config map (with decrypted secret values and
// environment variable fallbacks), the list of non-empty secret values for log redaction, and any
// missing required field keys.
func (s *Store) ResolveRuntimeConfig(ctx context.Context, p *Plugin) (map[string]any, []string, []string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	values := map[string]any{}
	if p == nil || len(p.Config) == 0 {
		return values, nil, nil, nil
	}
	var stored storedPluginConfig
	if s != nil {
		stored, _ = s.readStoredConfigForPlugin(p)
	}
	var resolver *secref.Resolver
	var secrets []string
	var missing []string

	for _, field := range p.Config {
		raw, hasStored := stored.Values[field.Key]
		if field.Type == ConfigTypeSecret {
			str, _ := raw.(string)
			str = strings.TrimSpace(str)
			var secretVal string
			if str != "" && s != nil {
				if resolver == nil {
					resolver = secref.NewResolver(s.effectiveSecretSource())
				}
				res, err := resolver.ResolveString(ctx, str, secref.Options{EnvMissing: secref.EnvMissingWarn})
				if err != nil {
					return nil, nil, nil, fmt.Errorf("resolve secret %q: %w", field.Key, err)
				}
				secretVal = strings.TrimSpace(res.Value)
			}
			if secretVal == "" && field.Env != "" {
				secretVal = strings.TrimSpace(os.Getenv(field.Env))
			}
			values[field.Key] = secretVal
			if secretVal != "" {
				secrets = append(secrets, secretVal)
			} else if field.Required {
				missing = append(missing, field.Key)
			}
			continue
		}

		var effective any
		var present bool
		if hasStored {
			if v, ok, err := coerceNonSecretValue(field, raw); err == nil && ok {
				effective, present = v, true
			}
		}
		if !present && field.Env != "" {
			if envRaw := strings.TrimSpace(os.Getenv(field.Env)); envRaw != "" {
				if v, ok, err := coerceNonSecretValue(field, envRaw); err == nil && ok {
					effective, present = v, true
				}
			}
		}
		if !present && field.Default != nil {
			effective, present = field.Default, true
		}
		if !present && field.Type == ConfigTypeBoolean {
			effective, present = false, true
		}
		if effective != nil {
			values[field.Key] = effective
		}
		if field.Required && isMissingRequiredValue(field, effective, present) {
			missing = append(missing, field.Key)
		}
	}
	return values, secrets, missing, nil
}
