//! The update check of the desktop app: internal/updatecheck (and the Wails app's check) in Rust.
//! It reads a release channel's `update.json`, compares versions and, with auto update on,
//! downloads and verifies the package into the user cache. It also says whether that package can be
//! installed here by the app itself (src/update_install.rs does that, on the person's press): only
//! from a manifest whose detached signature verifies against the public key compiled in.
use std::{
    collections::HashMap,
    io::Read,
    path::{Path, PathBuf},
};

use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};

use crate::{config::AutoUpdate, update_install::Package};

pub const CHANNEL_COMMUNITY: &str = "community";
pub const CHANNEL_PRO: &str = "pro";
pub const DEFAULT_BASE_URL: &str = "https://downloads.mistermorph.com";

/// The channel this binary was built for (the `pro` cargo feature, the Go `pro` build tag).
pub const BUILD_CHANNEL: &str = if cfg!(feature = "pro") { CHANNEL_PRO } else { CHANNEL_COMMUNITY };

/// The desktop app's version, set at build time (`MISTERMORPH_DESKTOP_VERSION`), `dev` otherwise.
pub const DESKTOP_VERSION: &str = match option_env!("MISTERMORPH_DESKTOP_VERSION") {
    Some(v) => v,
    None => "dev",
};

/// What a manifest's signature is made over, in front of the file's exact bytes, so the key signs
/// nothing else by accident. internal/updatesign (Go) signs with the same bytes.
pub const SIGNATURE_CONTEXT: &[u8] = b"mistermorph update manifest v1\n";

/// The public key update manifests are signed with: `update-signing.pub`, compiled in by build.rs
/// (the 32-byte Ed25519 key in standard base64). Empty when the file is absent or empty: then no
/// update is installed by the app.
const SIGNING_PUBLIC_KEY: &str = env!("MISTERMORPH_UPDATE_SIGNING_PUB");

/// The compiled-in public key, if there is one.
pub fn signing_key() -> Option<[u8; 32]> {
    parse_public_key(SIGNING_PUBLIC_KEY)
}

/// A public key file's content: 32 bytes in standard base64, space around it trimmed.
pub fn parse_public_key(text: &str) -> Option<[u8; 32]> {
    use base64::Engine;
    base64::engine::general_purpose::STANDARD.decode(text.trim()).ok()?.try_into().ok()
}

/// What a manifest's signature says of it.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Signature {
    /// No public key is compiled in: nothing can be verified.
    NoKey,
    /// The release published no signature beside the manifest (or it could not be fetched).
    Unsigned,
    /// There is a signature and it is not the key's over this manifest.
    Bad,
    Good,
}

/// Verifies `signature` (the `.sig` file's content: the signature in standard base64) over the
/// manifest's exact bytes with `key`.
pub fn verify_manifest(key: Option<&[u8; 32]>, manifest: &[u8], signature: Option<&str>) -> Signature {
    use base64::Engine;
    let Some(key) = key else {
        return Signature::NoKey;
    };
    let Some(signature) = signature else {
        return Signature::Unsigned;
    };
    let Ok(key) = ed25519_dalek::VerifyingKey::from_bytes(key) else {
        return Signature::Bad;
    };
    let Ok(raw) = base64::engine::general_purpose::STANDARD.decode(signature.trim()) else {
        return Signature::Bad;
    };
    let Ok(raw) = <[u8; 64]>::try_from(raw) else {
        return Signature::Bad;
    };
    let message = [SIGNATURE_CONTEXT, manifest].concat();
    match key.verify_strict(&message, &ed25519_dalek::Signature::from_bytes(&raw)) {
        Ok(()) => Signature::Good,
        Err(_) => Signature::Bad,
    }
}

pub fn channels() -> [&'static str; 2] {
    [CHANNEL_COMMUNITY, CHANNEL_PRO]
}

/// Lowercased and trimmed; empty means the build channel.
pub fn normalize_channel(channel: &str) -> Result<String, String> {
    let channel = channel.trim().to_lowercase();
    if channel.is_empty() {
        return Ok(BUILD_CHANNEL.to_owned());
    }
    if channels().contains(&channel.as_str()) {
        return Ok(channel);
    }
    Err(format!("unknown release channel {channel:?} (want one of {})", channels().join(", ")))
}

pub fn manifest_url(base_url: &str, channel: &str) -> String {
    let base = base_url.trim().trim_end_matches('/');
    let base = if base.is_empty() { DEFAULT_BASE_URL } else { base };
    format!("{base}/{channel}/latest/update.json")
}

#[derive(Debug, Clone, Default)]
pub struct Options {
    pub auto_download: bool,
    /// Download and verify the release package on an interactive UI check even when background
    /// `auto_download` is off, provided the manifest signature is valid and this running package
    /// can install it (`Restart to update`).
    pub download_if_installable: bool,
    pub cache_dir: Option<PathBuf>,
    pub current_version: String,
    pub channel: String,
    pub manifest_url: String,
    pub goos: String,
    pub goarch: String,
    /// What the running app is installed as, for whether an update can be installed here.
    pub package: Package,
}

impl Options {
    /// The options of a check with the desktop config (newDesktopUpdateCheckOptions).
    pub fn desktop(cfg: &AutoUpdate) -> Options {
        Options {
            auto_download: cfg.enabled,
            download_if_installable: false,
            cache_dir: if cfg.enabled { crate::paths::update_cache_dir() } else { None },
            current_version: DESKTOP_VERSION.to_owned(),
            channel: cfg.channel.clone(),
            package: Package::running(),
            ..Default::default()
        }
    }

    /// Options for an interactive check triggered from Settings › System (`morph.desktop.checkUpdate`):
    /// downloads a signed, installable package even when background startup `auto_update` is off.
    pub fn desktop_interactive(cfg: &AutoUpdate) -> Options {
        Options {
            auto_download: cfg.enabled,
            download_if_installable: true,
            cache_dir: crate::paths::update_cache_dir(),
            current_version: DESKTOP_VERSION.to_owned(),
            channel: cfg.channel.clone(),
            package: Package::running(),
            ..Default::default()
        }
    }
}

pub fn resolve_manifest_url(opts: &Options) -> Result<String, String> {
    if !opts.manifest_url.trim().is_empty() {
        return Ok(opts.manifest_url.trim().to_owned());
    }
    Ok(manifest_url(DEFAULT_BASE_URL, &normalize_channel(&opts.channel)?))
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct Manifest {
    #[serde(default)]
    pub version: String,
    #[serde(default)]
    pub release_date: String,
    #[serde(default)]
    pub release_notes: String,
    #[serde(default)]
    pub platforms: HashMap<String, Platform>,
    #[serde(default)]
    pub mandatory: bool,
}

#[derive(Debug, Clone, Default, Deserialize)]
pub struct Platform {
    #[serde(default)]
    pub url: String,
    #[serde(default)]
    pub size: i64,
    #[serde(default)]
    pub checksum: String,
}

/// The JSON the Go check returned (`updatecheck.Result`), field for field, and after those what
/// only this app tells: whether it can install the update itself (`installable`,
/// `install_reason`). The Go result does not carry these: the server installs nothing.
#[derive(Debug, Clone, Default, Serialize, PartialEq, Eq)]
pub struct CheckResult {
    pub status: String,
    pub channel: String,
    pub current_channel: String,
    pub channel_switch: bool,
    pub current_version: String,
    pub latest_version: String,
    pub platform: String,
    pub update_available: bool,
    pub mandatory: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub release_date: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub release_notes: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub asset_url: String,
    #[serde(skip_serializing_if = "is_zero")]
    pub asset_size: i64,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub checksum: String,
    pub downloaded: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub download_status: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub download_path: String,
    /// The downloaded package can be installed here by the app (`morph.desktop.installUpdate`).
    pub installable: bool,
    /// Why not, when `installable` is false: one of the `REASON_*` words.
    #[serde(skip_serializing_if = "String::is_empty")]
    pub install_reason: String,
}

/// Why the app does not install an update itself (`CheckResult::install_reason`), in the order
/// they are looked at.
pub const REASON_UNSUPPORTED_OS: &str = "unsupported_os";
pub const REASON_NO_KEY: &str = "no_key";
pub const REASON_UNSIGNED: &str = "unsigned";
pub const REASON_BAD_SIGNATURE: &str = "bad_signature";
pub const REASON_NOT_NEWER: &str = "not_newer";
pub const REASON_PACKAGE_FORMAT: &str = "package_format";
pub const REASON_TRANSLOCATED: &str = "translocated";
pub const REASON_NOT_WRITABLE: &str = "not_writable";
pub const REASON_NOT_DOWNLOADED: &str = "not_downloaded";

/// A downloaded package of a signed manifest: what `morph.desktop.installUpdate` installs. The
/// checksum is the signed manifest's, and the file is checked against it again when installed.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Verified {
    pub version: String,
    pub path: PathBuf,
    pub checksum: String,
}

impl CheckResult {
    /// The package to install, when the check found it installable.
    pub fn verified_download(&self) -> Option<Verified> {
        (self.installable && !self.download_path.is_empty()).then(|| Verified {
            version: self.latest_version.clone(),
            path: PathBuf::from(&self.download_path),
            checksum: self.checksum.clone(),
        })
    }
}

/// Why the update `result` found is not installed by the app itself, or `None` when it can be.
/// Only a manifest signed by the compiled-in key counts; then a version to move to (newer, or
/// another channel's), a package this install can be replaced with, and the file downloaded and
/// checked against the manifest's SHA-256.
pub fn install_block(goos: &str, signature: Signature, result: &CheckResult, package: &Package) -> Option<&'static str> {
    if goos != "linux" && goos != "darwin" {
        return Some(REASON_UNSUPPORTED_OS);
    }
    match signature {
        Signature::NoKey => return Some(REASON_NO_KEY),
        Signature::Unsigned => return Some(REASON_UNSIGNED),
        Signature::Bad => return Some(REASON_BAD_SIGNATURE),
        Signature::Good => {}
    }
    if !result.update_available {
        return Some(REASON_NOT_NEWER);
    }
    if let Some(reason) = package.block(goos, &asset_name(&result.asset_url, &result.latest_version, &result.platform)) {
        return Some(reason);
    }
    if !result.downloaded {
        return Some(REASON_NOT_DOWNLOADED);
    }
    None
}

fn is_zero(v: &i64) -> bool {
    *v == 0
}

/// Checks for an update, and whether this app can install it: against the compiled-in key.
pub fn check(opts: &Options) -> Result<CheckResult, String> {
    check_with_key(opts, signing_key())
}

fn check_with_key(opts: &Options, key: Option<[u8; 32]>) -> Result<CheckResult, String> {
    let channel = normalize_channel(&opts.channel)?;
    let url = resolve_manifest_url(&Options { channel: channel.clone(), ..opts.clone() })?;
    let (manifest, raw) = match fetch_manifest(&url) {
        Ok(m) => m,
        Err(FetchError::NotFound) => return Err(format!("no {channel} release has been published yet")),
        Err(FetchError::Other(e)) => return Err(e),
    };
    // The signature is beside the manifest; without a key there is nothing to check it with.
    let signature = match &key {
        Some(key) => verify_manifest(Some(key), &raw, fetch_signature(&signature_url(&url)).as_deref()),
        None => Signature::NoKey,
    };
    evaluate(opts, &channel, manifest, signature)
}

/// Where a manifest's detached signature is: `…/latest/update.json.sig`.
pub fn signature_url(manifest_url: &str) -> String {
    format!("{}.sig", manifest_url.trim())
}

/// The check after the manifest is fetched and its signature looked at.
fn evaluate(opts: &Options, channel: &str, manifest: Manifest, signature: Signature) -> Result<CheckResult, String> {
    let goos = if opts.goos.trim().is_empty() { go_os() } else { opts.goos.trim().to_owned() };
    let mut result = evaluate_release(opts, channel, &manifest)?;
    if !result.downloaded
        && result.update_available
        && opts.download_if_installable
        && (goos == "linux" || goos == "darwin")
        && signature == Signature::Good
        && opts
            .package
            .block(&goos, &asset_name(&result.asset_url, &result.latest_version, &result.platform))
            .is_none()
        && let Some(platform) = manifest.platforms.get(&result.platform)
    {
        let (path, status) = download_asset(opts, channel, &result.latest_version, &result.platform, platform)?;
        result.status = "downloaded".to_owned();
        result.downloaded = true;
        result.download_status = status.to_owned();
        result.download_path = path.display().to_string();
    }
    let block = install_block(&goos, signature, &result, &opts.package);
    result.installable = block.is_none();
    result.install_reason = block.unwrap_or_default().to_owned();
    Ok(result)
}

/// The release against this app: what the Go check answers.
fn evaluate_release(opts: &Options, channel: &str, manifest: &Manifest) -> Result<CheckResult, String> {
    let goos = if opts.goos.trim().is_empty() { go_os() } else { opts.goos.trim().to_owned() };
    let goarch = if opts.goarch.trim().is_empty() { go_arch() } else { opts.goarch.trim().to_owned() };
    let key = platform_key(&goos, &goarch);
    let platform = manifest
        .platforms
        .get(&key)
        .ok_or_else(|| format!("update manifest has no platform {key:?}"))?;
    if platform.url.trim().is_empty() {
        return Err(format!("update manifest platform {key:?} has empty url"));
    }
    if platform.checksum.trim().is_empty() {
        return Err(format!("update manifest platform {key:?} has empty checksum"));
    }
    let current = normalize_version(&opts.current_version);
    let latest = normalize_version(&manifest.version);
    if latest.is_empty() {
        return Err("update manifest has empty version".to_owned());
    }
    let mut result = CheckResult {
        status: "up_to_date".to_owned(),
        channel: channel.to_owned(),
        current_channel: BUILD_CHANNEL.to_owned(),
        channel_switch: channel != BUILD_CHANNEL,
        current_version: current.clone(),
        latest_version: latest.clone(),
        platform: key.clone(),
        mandatory: manifest.mandatory,
        release_date: manifest.release_date.trim().to_owned(),
        release_notes: manifest.release_notes.clone(),
        asset_url: platform.url.trim().to_owned(),
        asset_size: platform.size,
        checksum: platform.checksum.trim().to_owned(),
        ..Default::default()
    };
    if !result.channel_switch {
        match compare_versions(&current, &latest) {
            None => {
                result.status = "current_version_unknown".to_owned();
                return Ok(result);
            }
            Some(order) if order >= 0 => return Ok(result),
            _ => {}
        }
    }
    result.status = "update_available".to_owned();
    result.update_available = true;
    if opts.auto_download {
        let (path, status) = download_asset(opts, channel, &latest, &key, platform)?;
        result.status = "downloaded".to_owned();
        result.downloaded = true;
        result.download_status = status.to_owned();
        result.download_path = path.display().to_string();
    }
    Ok(result)
}

enum FetchError {
    NotFound,
    Other(String),
}

/// The manifest and the exact bytes it was read from, which are what its signature is over.
fn fetch_manifest(url: &str) -> Result<(Manifest, Vec<u8>), FetchError> {
    let agent = crate::http::agent_for(url, Some(std::time::Duration::from_secs(60)));
    let mut response = agent
        .get(url)
        .header("Accept", "application/json")
        .call()
        .map_err(|e| FetchError::Other(e.to_string()))?;
    let status = response.status().as_u16();
    if status == 404 {
        return Err(FetchError::NotFound);
    }
    if !(200..300).contains(&status) {
        return Err(FetchError::Other(format!("update manifest http status {status}")));
    }
    let body = response
        .body_mut()
        .with_config()
        .limit(4 << 20)
        .read_to_vec()
        .map_err(|e| FetchError::Other(format!("decode update manifest: {e}")))?;
    let manifest = serde_json::from_slice(&body).map_err(|e| FetchError::Other(format!("decode update manifest: {e}")))?;
    Ok((manifest, body))
}

/// The signature file's content, or `None` when there is none to read: the release is unsigned
/// (404), or the file could not be fetched, which installs nothing either.
fn fetch_signature(url: &str) -> Option<String> {
    let agent = crate::http::agent_for(url, Some(std::time::Duration::from_secs(60)));
    let mut response = agent.get(url).call().ok()?;
    if !(200..300).contains(&response.status().as_u16()) {
        return None;
    }
    let body = response.body_mut().with_config().limit(4096).read_to_vec().ok()?;
    String::from_utf8(body).ok()
}

fn download_asset(
    opts: &Options,
    channel: &str,
    version: &str,
    key: &str,
    platform: &Platform,
) -> Result<(PathBuf, &'static str), String> {
    let cache = opts
        .cache_dir
        .clone()
        .or_else(|| dirs::cache_dir().map(|d| d.join("mistermorph").join("updates")))
        .ok_or("resolve update cache dir: no cache directory")?;
    // Channels share version numbers and asset names, so keep their caches apart.
    let dir = cache.join(channel).join(sanitize_tag(version));
    std::fs::create_dir_all(&dir).map_err(|e| format!("create update cache dir: {e}"))?;
    let path = dir.join(asset_name(&platform.url, version, key));
    if path.exists() && verify_checksum(&path, &platform.checksum).is_ok() {
        return Ok((path, "cached"));
    }
    download_file(&path, &platform.url, &[]).map_err(|e| format!("download update asset: {e}"))?;
    if let Err(err) = verify_checksum(&path, &platform.checksum) {
        let _ = std::fs::remove_file(&path);
        return Err(err);
    }
    Ok((path, "downloaded"))
}

/// Downloads `url` to `path` through a temporary file.
pub fn download_file(path: &Path, url: &str, headers: &[(String, String)]) -> Result<(), String> {
    let agent = crate::http::agent_for(url, None);
    let mut request = agent.get(url.trim());
    for (name, value) in headers {
        request = request.header(name, value);
    }
    let mut response = request.call().map_err(|e| e.to_string())?;
    let status = response.status().as_u16();
    if !(200..300).contains(&status) {
        return Err(format!("http status {status}"));
    }
    let mut tmp = path.as_os_str().to_owned();
    tmp.push(".tmp");
    let tmp = PathBuf::from(tmp);
    let result = (|| {
        let mut file = std::fs::File::create(&tmp).map_err(|e| e.to_string())?;
        std::io::copy(&mut response.body_mut().as_reader(), &mut file).map_err(|e| e.to_string())?;
        std::fs::rename(&tmp, path).map_err(|e| e.to_string())
    })();
    if result.is_err() {
        let _ = std::fs::remove_file(&tmp);
    }
    result
}

pub fn verify_checksum(path: &Path, checksum: &str) -> Result<(), String> {
    let want = parse_sha256(checksum)?;
    let mut file = std::fs::File::open(path).map_err(|e| e.to_string())?;
    let mut hasher = Sha256::new();
    let mut buf = vec![0u8; 64 * 1024];
    loop {
        let n = file.read(&mut buf).map_err(|e| e.to_string())?;
        if n == 0 {
            break;
        }
        hasher.update(&buf[..n]);
    }
    if hasher.finalize().as_slice() != want.as_slice() {
        return Err("update asset checksum mismatch".to_owned());
    }
    Ok(())
}

pub fn parse_sha256(checksum: &str) -> Result<Vec<u8>, String> {
    let lower = checksum.trim().to_lowercase();
    let hex_part = lower.strip_prefix("sha256:").unwrap_or(&lower);
    if hex_part.is_empty() {
        return Err("empty update checksum".to_owned());
    }
    let raw = hex::decode(hex_part).map_err(|e| format!("decode update checksum: {e}"))?;
    if raw.len() != 32 {
        return Err(format!("invalid update checksum length {}", raw.len()));
    }
    Ok(raw)
}

pub fn asset_name(raw_url: &str, version: &str, key: &str) -> String {
    if let Ok(parsed) = url::Url::parse(raw_url.trim())
        && let Some(base) = parsed.path().rsplit('/').next()
        && !base.trim().is_empty()
        && base != "."
    {
        return sanitize_filename(base);
    }
    sanitize_filename(&format!("mistermorph-desktop-{key}-{}", sanitize_tag(version)))
}

/// `macos-arm64`, `linux-amd64`, `windows-amd64`.
pub fn platform_key(goos: &str, goarch: &str) -> String {
    let (goos, goarch) = (goos.trim(), goarch.trim());
    if goos == "darwin" { format!("macos-{goarch}") } else { format!("{goos}-{goarch}") }
}

/// Go's `runtime.GOOS` for this build.
pub fn go_os() -> String {
    match std::env::consts::OS {
        "macos" => "darwin".to_owned(),
        os => os.to_owned(),
    }
}

/// Go's `runtime.GOARCH` for this build.
pub fn go_arch() -> String {
    match std::env::consts::ARCH {
        "x86_64" => "amd64".to_owned(),
        "aarch64" => "arm64".to_owned(),
        "x86" => "386".to_owned(),
        arch => arch.to_owned(),
    }
}

pub fn normalize_version(version: &str) -> String {
    let v = version.trim();
    v.strip_prefix('v').unwrap_or(v).to_owned()
}

/// -1, 0 or 1 as `current` is older than, the same as or newer than `latest`; `None` when
/// either is not a version (`dev`).
pub fn compare_versions(current: &str, latest: &str) -> Option<i32> {
    let a = parse_version(current)?;
    let b = parse_version(latest)?;
    Some(compare_parsed(&a, &b))
}

struct Parsed {
    parts: Vec<u64>,
    pre: String,
}

fn parse_version(version: &str) -> Option<Parsed> {
    let version = normalize_version(version);
    if version.is_empty() || version.eq_ignore_ascii_case("dev") {
        return None;
    }
    let version = version.split_once('+').map_or(version.as_str(), |(before, _)| before);
    let (core, pre) = version.split_once('-').unwrap_or((version, ""));
    let mut parts = Vec::new();
    for segment in core.split('.') {
        if segment.is_empty() || !segment.bytes().all(|b| b.is_ascii_digit()) {
            return None;
        }
        parts.push(segment.parse().ok()?);
    }
    Some(Parsed { parts, pre: pre.to_owned() })
}

fn compare_parsed(a: &Parsed, b: &Parsed) -> i32 {
    for i in 0..a.parts.len().max(b.parts.len()) {
        let av = a.parts.get(i).copied().unwrap_or(0);
        let bv = b.parts.get(i).copied().unwrap_or(0);
        if av != bv {
            return if av < bv { -1 } else { 1 };
        }
    }
    if a.pre == b.pre {
        0
    } else if a.pre.is_empty() {
        1
    } else if b.pre.is_empty() || a.pre < b.pre {
        -1
    } else {
        1
    }
}

pub fn sanitize_tag(tag: &str) -> String {
    let t = tag.trim();
    let t = t.strip_prefix('v').unwrap_or(t).trim().replace([' ', '/'], "_");
    if t.is_empty() { "latest".to_owned() } else { t }
}

fn sanitize_filename(name: &str) -> String {
    let n = name.trim().replace(['/', '\\'], "_");
    if n.is_empty() || n == "." { "update-asset".to_owned() } else { n }
}

/// The check the console asks for (`morph.desktop.checkUpdate`): the saved config, read again so
/// a channel changed in the console applies, with `channel` overriding it when given.
pub fn desktop_check(config_path: Option<&Path>, fallback: &AutoUpdate, channel: Option<String>, log: &crate::desktop_log::DesktopLog) -> Result<CheckResult, String> {
    let mut cfg = match config_path {
        Some(path) => crate::config::load_auto_update(Some(path)).unwrap_or_else(|_| fallback.clone()),
        None => fallback.clone(),
    };
    if let Some(channel) = channel {
        cfg.channel = channel.trim().to_owned();
    }
    let opts = Options::desktop_interactive(&cfg);
    let resolved = normalize_channel(&opts.channel).unwrap_or_default();
    let url = resolve_manifest_url(&opts).unwrap_or_default();
    log.line(&format!("desktop_update check_update channel={resolved:?} manifest_url={url:?}"));
    check(&opts).inspect_err(|err| {
        log.line(&format!(
            "desktop_update check_update_failed manifest_url={url:?} error={:?}",
            crate::desktop_log::compact(err, 1000)
        ));
    })
}

/// The check at startup when `auto_update.enabled` (startDesktopAutoUpdateCheck), in the background.
pub fn start_auto_check(cfg: AutoUpdate, log: std::sync::Arc<crate::desktop_log::DesktopLog>) {
    if !cfg.enabled {
        return;
    }
    std::thread::spawn(move || {
        let opts = Options::desktop(&cfg);
        let channel = normalize_channel(&opts.channel).unwrap_or_default();
        let url = resolve_manifest_url(&opts).unwrap_or_default();
        log.line(&format!("desktop_update auto_update_check channel={channel:?} manifest_url={url:?}"));
        match check(&opts) {
            Ok(r) => log.line(&format!(
                "desktop_update auto_update_checked status={:?} channel={:?} current={:?} latest={:?} platform={:?} downloaded={} installable={} install_reason={:?}",
                r.status, r.channel, r.current_version, r.latest_version, r.platform, r.downloaded, r.installable, r.install_reason
            )),
            Err(err) => log.line(&format!(
                "desktop_update auto_update_failed manifest_url={url:?} error={:?}",
                crate::desktop_log::compact(&err, 1000)
            )),
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn compares_versions() {
        assert_eq!(compare_versions("0.2.41", "0.2.42"), Some(-1));
        assert_eq!(compare_versions("v0.2.42", "0.2.42"), Some(0));
        assert_eq!(compare_versions("0.3", "0.2.99"), Some(1));
        assert_eq!(compare_versions("1.0", "1.0.0"), Some(0));
        assert_eq!(compare_versions("1.0.0-rc.1", "1.0.0"), Some(-1));
        assert_eq!(compare_versions("1.0.0", "1.0.0-rc.1"), Some(1));
        assert_eq!(compare_versions("1.0.0-rc.1", "1.0.0-rc.2"), Some(-1));
        assert_eq!(compare_versions("1.0.0+build.5", "1.0.0"), Some(0));
        assert_eq!(compare_versions("dev", "1.0.0"), None);
        assert_eq!(compare_versions("0.2.42-3-gabc-dirty", "0.2.42"), Some(-1));
        assert_eq!(compare_versions("1..2", "1.2"), None);
        assert_eq!(compare_versions("1.x", "1.2"), None);
        assert_eq!(compare_versions("", "1.2"), None);
    }

    #[test]
    fn normalizes_channels() {
        assert_eq!(normalize_channel("").unwrap(), BUILD_CHANNEL);
        assert_eq!(normalize_channel(" PRO ").unwrap(), "pro");
        assert!(normalize_channel("beta").unwrap_err().contains("unknown release channel"));
        assert_eq!(manifest_url("", "pro"), "https://downloads.mistermorph.com/pro/latest/update.json");
        assert_eq!(manifest_url("https://x.test/", "community"), "https://x.test/community/latest/update.json");
    }

    #[test]
    fn names_platforms() {
        assert_eq!(platform_key("darwin", "arm64"), "macos-arm64");
        assert_eq!(platform_key("linux", "amd64"), "linux-amd64");
        assert!(!go_os().is_empty() && !go_arch().is_empty());
    }

    #[test]
    fn parses_checksums() {
        let hex = "a".repeat(64);
        assert_eq!(parse_sha256(&format!("sha256:{hex}")).unwrap().len(), 32);
        assert_eq!(parse_sha256(&hex.to_uppercase()).unwrap().len(), 32);
        assert!(parse_sha256("").unwrap_err().contains("empty"));
        assert!(parse_sha256("abcd").unwrap_err().contains("length 2"));
        assert!(parse_sha256("zz").unwrap_err().contains("decode"));
    }

    #[test]
    fn names_assets() {
        assert_eq!(asset_name("https://d.test/c/v1/MrMorph-linux-amd64.tar.gz", "1.0", "linux-amd64"), "MrMorph-linux-amd64.tar.gz");
        assert_eq!(asset_name("::", "v1.0", "linux-amd64"), "mistermorph-desktop-linux-amd64-1.0");
        assert_eq!(sanitize_tag("v1 2/3"), "1_2_3");
        assert_eq!(sanitize_tag(""), "latest");
    }

    fn manifest(version: &str) -> Manifest {
        let mut platforms = HashMap::new();
        platforms.insert(
            platform_key("linux", "amd64"),
            Platform { url: "https://d.test/a.tar.gz".into(), size: 7, checksum: "a".repeat(64) },
        );
        Manifest { version: version.into(), platforms, ..Default::default() }
    }

    fn opts(current: &str, channel: &str) -> Options {
        Options { current_version: current.into(), channel: channel.into(), goos: "linux".into(), goarch: "amd64".into(), ..Default::default() }
    }

    #[test]
    fn evaluates_manifests() {
        let r = evaluate(&opts("0.2.41", ""), BUILD_CHANNEL, manifest("v0.2.42"), Signature::NoKey).unwrap();
        assert_eq!((r.status.as_str(), r.update_available, r.latest_version.as_str()), ("update_available", true, "0.2.42"));
        let r = evaluate(&opts("0.2.42", ""), BUILD_CHANNEL, manifest("0.2.42"), Signature::NoKey).unwrap();
        assert_eq!((r.status.as_str(), r.update_available), ("up_to_date", false));
        let r = evaluate(&opts("dev", ""), BUILD_CHANNEL, manifest("0.2.42"), Signature::NoKey).unwrap();
        assert_eq!(r.status, "current_version_unknown");
        // Another channel offers its latest release whatever the version.
        let other = if BUILD_CHANNEL == CHANNEL_PRO { CHANNEL_COMMUNITY } else { CHANNEL_PRO };
        let r = evaluate(&opts("9.9.9", other), other, manifest("0.2.42"), Signature::NoKey).unwrap();
        assert!(r.channel_switch && r.update_available);
        let mut m = manifest("1.0");
        m.platforms.clear();
        assert!(evaluate(&opts("0.1", ""), BUILD_CHANNEL, m, Signature::NoKey).unwrap_err().contains("no platform \"linux-amd64\""));
        assert!(evaluate(&opts("0.1", ""), BUILD_CHANNEL, manifest(" "), Signature::NoKey).unwrap_err().contains("empty version"));
    }

    #[test]
    fn result_json_matches_go() {
        let r = evaluate(&opts("0.2.42", ""), BUILD_CHANNEL, manifest("0.2.42"), Signature::NoKey).unwrap();
        let json = serde_json::to_value(&r).unwrap();
        assert_eq!(json["status"], "up_to_date");
        assert_eq!(json["asset_size"], 7);
        assert!(json.get("download_path").is_none());
        assert!(json.get("release_notes").is_none());
        assert_eq!(json["downloaded"], false);
    }

    #[test]
    fn the_result_tells_the_console_whether_the_app_installs_it() {
        let r = evaluate(&opts("0.2.41", ""), BUILD_CHANNEL, manifest("0.2.42"), Signature::Unsigned).unwrap();
        let json = serde_json::to_value(&r).unwrap();
        assert_eq!((json["installable"].clone(), json["install_reason"].clone()), (false.into(), "unsigned".into()));
        // Installable: the flag alone, no reason.
        let r = CheckResult { installable: true, ..r };
        let r = CheckResult { install_reason: String::new(), ..r };
        let json = serde_json::to_value(&r).unwrap();
        assert_eq!(json["installable"], true);
        assert!(json.get("install_reason").is_none());
    }

    // The key pair of internal/updatesign's Go test, made as the release's key was: `openssl
    // genpkey -algorithm ed25519`, the last 32 bytes of the DER private key (the seed, which Go's
    // ed25519.NewKeyFromSeed signs with) and of the DER public key. The signature is openssl's
    // over SIGNATURE_CONTEXT and the manifest, and the one the Go test requires Sign to return.
    const FIXED_PUBLIC_KEY: &str = "A6EHv/POEL4dcN0Y50vAmWfk1jCbpQ1fHdyGZBJVMbg=";
    const FIXED_MANIFEST: &[u8] = b"{\"version\":\"1.2.3\"}\n";
    const FIXED_SIGNATURE: &str = "FeXV7Kj0NBD18hRSm347IVYIoci4eQcYF6mtq58yweh+0byYHFvEegajelMNShDDaxN23f07dtJSC/umD00ZCg==";
    // Another key: the public key of the seed of 32 bytes of 0x01, from openssl too.
    const OTHER_PUBLIC_KEY: &str = "iojj3XQJ8ZX9UtstPLpdcspnCb8dlBIb83SIAbQPb1w=";

    #[test]
    fn verifies_a_signature_made_from_the_seed_in_go() {
        let key = parse_public_key(&format!("{FIXED_PUBLIC_KEY}\n")).unwrap();
        // The file as it is published: the base64 and a newline.
        let file = format!("{FIXED_SIGNATURE}\n");
        assert_eq!(verify_manifest(Some(&key), FIXED_MANIFEST, Some(&file)), Signature::Good);
    }

    #[test]
    fn refuses_what_the_key_did_not_sign() {
        let key = parse_public_key(FIXED_PUBLIC_KEY).unwrap();
        let other = parse_public_key(OTHER_PUBLIC_KEY).unwrap();
        // The wrong key.
        assert_eq!(verify_manifest(Some(&other), FIXED_MANIFEST, Some(FIXED_SIGNATURE)), Signature::Bad);
        // An altered manifest: one byte, or only the space the file ends with.
        assert_eq!(verify_manifest(Some(&key), b"{\"version\":\"1.2.4\"}\n", Some(FIXED_SIGNATURE)), Signature::Bad);
        assert_eq!(verify_manifest(Some(&key), b"{\"version\":\"1.2.3\"}", Some(FIXED_SIGNATURE)), Signature::Bad);
        // No signature file.
        assert_eq!(verify_manifest(Some(&key), FIXED_MANIFEST, None), Signature::Unsigned);
        // No key in the build: nothing verifies, whatever is published.
        assert_eq!(verify_manifest(None, FIXED_MANIFEST, Some(FIXED_SIGNATURE)), Signature::NoKey);
        assert_eq!(verify_manifest(None, FIXED_MANIFEST, None), Signature::NoKey);
        // What is no signature at all.
        for text in ["", "not base64!", "AAAA", FIXED_PUBLIC_KEY] {
            assert_eq!(verify_manifest(Some(&key), FIXED_MANIFEST, Some(text)), Signature::Bad, "{text:?}");
        }
        // An altered signature.
        let mut altered = FIXED_SIGNATURE.to_owned();
        altered.replace_range(0..1, "G");
        assert_eq!(verify_manifest(Some(&key), FIXED_MANIFEST, Some(&altered)), Signature::Bad);
        // The key's signature over the manifest alone, without the context, is not a manifest's.
        use base64::Engine;
        use ed25519_dalek::Signer;
        let seed: [u8; 32] = std::array::from_fn(|i| i as u8);
        let signing = ed25519_dalek::SigningKey::from_bytes(&seed);
        assert_eq!(signing.verifying_key().to_bytes(), key, "the fixed seed is the fixed public key's");
        let encode = |message: &[u8]| base64::engine::general_purpose::STANDARD.encode(signing.sign(message).to_bytes());
        assert_eq!(verify_manifest(Some(&key), FIXED_MANIFEST, Some(&encode(FIXED_MANIFEST))), Signature::Bad);
        assert_eq!(encode(&[SIGNATURE_CONTEXT, FIXED_MANIFEST].concat()), FIXED_SIGNATURE);
    }

    #[test]
    fn reads_public_keys() {
        assert!(parse_public_key(FIXED_PUBLIC_KEY).is_some());
        assert!(parse_public_key("").is_none());
        assert!(parse_public_key("AAAA").is_none());
        assert!(parse_public_key("not a key").is_none());
        // The key of this build: none, or one that reads (build.rs refuses anything else).
        assert_eq!(signing_key().is_some(), !SIGNING_PUBLIC_KEY.is_empty());
        assert_eq!(signature_url(" https://d.test/community/latest/update.json "), "https://d.test/community/latest/update.json.sig");
    }

    fn found(update_available: bool, downloaded: bool, asset: &str) -> CheckResult {
        CheckResult {
            update_available,
            downloaded,
            latest_version: "1.2.3".into(),
            platform: "linux-amd64".into(),
            asset_url: format!("https://d.test/v1.2.3/{asset}"),
            ..Default::default()
        }
    }

    #[test]
    fn decides_whether_the_app_installs_an_update() {
        let dir = tempfile::tempdir().unwrap();
        let image = Package::AppImage(dir.path().join("MrMorph.AppImage"));
        let app = Package::MacApp(dir.path().join("MrMorph.app"));
        let ready = found(true, true, "MrMorph-linux-amd64.AppImage");
        let mac_ready = found(true, true, "MrMorph-darwin-arm64.tar.gz");

        assert_eq!(install_block("linux", Signature::Good, &ready, &image), None);
        assert_eq!(install_block("darwin", Signature::Good, &mac_ready, &app), None);

        // Only what is signed, by the key in the build.
        assert_eq!(install_block("linux", Signature::NoKey, &ready, &image), Some("no_key"));
        assert_eq!(install_block("linux", Signature::Unsigned, &ready, &image), Some("unsigned"));
        assert_eq!(install_block("linux", Signature::Bad, &ready, &image), Some("bad_signature"));
        assert_eq!(install_block("darwin", Signature::Bad, &mac_ready, &app), Some("bad_signature"));
        // Windows is not installed by the app, signed or not.
        assert_eq!(install_block("windows", Signature::Good, &found(true, true, "MrMorph-windows-amd64.zip"), &Package::Other), Some("unsupported_os"));
        // Nothing to move to.
        assert_eq!(install_block("linux", Signature::Good, &found(false, false, "MrMorph-linux-amd64.AppImage"), &image), Some("not_newer"));
        // The deb and the tarball's folder; a release whose Linux file is not the AppImage.
        assert_eq!(install_block("linux", Signature::Good, &ready, &Package::Other), Some("package_format"));
        assert_eq!(install_block("linux", Signature::Good, &found(true, true, "MrMorph-linux-amd64.tar.gz"), &image), Some("package_format"));
        assert_eq!(install_block("darwin", Signature::Good, &mac_ready, &Package::Other), Some("package_format"));
        let translocated = Package::MacApp(PathBuf::from("/private/var/folders/x/T/AppTranslocation/ABCD/d/MrMorph.app"));
        assert_eq!(install_block("darwin", Signature::Good, &mac_ready, &translocated), Some("translocated"));
        let nowhere = Package::AppImage(dir.path().join("gone/MrMorph.AppImage"));
        assert_eq!(install_block("linux", Signature::Good, &ready, &nowhere), Some("not_writable"));
        // Automatic updates off: found, not downloaded.
        assert_eq!(install_block("linux", Signature::Good, &found(true, false, "MrMorph-linux-amd64.AppImage"), &image), Some("not_downloaded"));

        // The first reason that holds is the one told.
        assert_eq!(install_block("linux", Signature::Unsigned, &found(false, false, "x.tar.gz"), &Package::Other), Some("unsigned"));
        assert_eq!(install_block("linux", Signature::Good, &found(false, false, "x.tar.gz"), &Package::Other), Some("not_newer"));
    }

    #[test]
    fn evaluating_sets_the_install_answer_on_every_result() {
        // Up to date, a development build, an update: each says why it is not installed here.
        let r = evaluate(&opts("0.2.42", ""), BUILD_CHANNEL, manifest("0.2.42"), Signature::Good).unwrap();
        assert_eq!((r.installable, r.install_reason.as_str()), (false, "not_newer"));
        let r = evaluate(&opts("dev", ""), BUILD_CHANNEL, manifest("0.2.42"), Signature::Good).unwrap();
        assert_eq!((r.installable, r.install_reason.as_str()), (false, "not_newer"));
        let r = evaluate(&opts("0.2.41", ""), BUILD_CHANNEL, manifest("0.2.42"), Signature::Good).unwrap();
        assert_eq!((r.installable, r.install_reason.as_str()), (false, "package_format"));
        assert_eq!(r.verified_download(), None);
        let r = evaluate(&opts("0.2.41", ""), BUILD_CHANNEL, manifest("0.2.42"), Signature::NoKey).unwrap();
        assert_eq!((r.installable, r.install_reason.as_str(), r.update_available), (false, "no_key", true));
        let mut windows = opts("0.2.41", "");
        windows.goos = "windows".into();
        let mut m = manifest("0.2.42");
        m.platforms.insert(platform_key("windows", "amd64"), Platform { url: "https://d.test/a.zip".into(), size: 7, checksum: "a".repeat(64) });
        let r = evaluate(&windows, BUILD_CHANNEL, m, Signature::Good).unwrap();
        assert_eq!((r.installable, r.install_reason.as_str()), (false, "unsupported_os"));
    }

    /// A release server on a loopback port: `files` by path, 404 for anything else.
    fn serve(files: Vec<(&'static str, Vec<u8>)>) -> String {
        use std::io::{BufRead, BufReader, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let base = format!("http://{}", listener.local_addr().unwrap());
        std::thread::spawn(move || {
            for stream in listener.incoming() {
                let Ok(mut stream) = stream else { break };
                let mut reader = BufReader::new(stream.try_clone().unwrap());
                let mut request = String::new();
                let _ = reader.read_line(&mut request);
                let mut line = String::new();
                while reader.read_line(&mut line).is_ok_and(|n| n > 2) {
                    line.clear();
                }
                let path = request.split_whitespace().nth(1).unwrap_or("");
                let (status, body) = match files.iter().find(|(name, _)| *name == path) {
                    Some((_, body)) => ("200 OK", body.clone()),
                    None => ("404 Not Found", Vec::new()),
                };
                let _ = write!(stream, "HTTP/1.1 {status}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n", body.len());
                let _ = stream.write_all(&body);
            }
        });
        base
    }

    /// The whole check against a release server, as an AppImage in a writable folder with
    /// automatic updates on, with `key` in the build.
    fn check_release(dir: &Path, base: &str, key: Option<&str>) -> CheckResult {
        let opts = Options {
            auto_download: true,
            cache_dir: Some(dir.join("cache")),
            current_version: "1.2.2".into(),
            manifest_url: format!("{base}/community/latest/update.json"),
            goos: "linux".into(),
            goarch: "amd64".into(),
            package: Package::AppImage(dir.join("MrMorph.AppImage")),
            ..Default::default()
        };
        check_with_key(&opts, key.map(|key| parse_public_key(key).unwrap())).unwrap()
    }

    #[test]
    fn a_check_installs_only_from_a_signed_manifest() {
        use base64::Engine;
        use sha2::Digest;
        let dir = tempfile::tempdir().unwrap();
        let package = b"\x7fELF the new app".to_vec();
        let manifest_for = |base: &str| {
            format!(
                "{{\"version\":\"1.2.3\",\"platforms\":{{\"linux-amd64\":{{\"url\":\"{base}/v1.2.3/MrMorph-linux-amd64.AppImage\",\"size\":{},\"checksum\":\"sha256:{}\"}}}}}}\n",
                package.len(),
                hex::encode(Sha256::digest(&package))
            )
            .into_bytes()
        };
        let asset = ("/v1.2.3/MrMorph-linux-amd64.AppImage", package.clone());

        // The package's server, whose address the manifest names; each case below has its own
        // server for the manifest. First: no `.sig` beside the manifest.
        let base = serve(vec![asset]);
        let manifest = manifest_for(&base);
        let front = serve(vec![("/community/latest/update.json", manifest.clone())]);
        let r = check_release(dir.path(), &front, Some(FIXED_PUBLIC_KEY));
        assert_eq!((r.status.as_str(), r.downloaded, r.installable, r.install_reason.as_str()), ("downloaded", true, false, "unsigned"));
        assert_eq!(r.verified_download(), None);

        // A signature that is not this manifest's (the fixed manifest's).
        let front = serve(vec![
            ("/community/latest/update.json", manifest.clone()),
            ("/community/latest/update.json.sig", format!("{FIXED_SIGNATURE}\n").into_bytes()),
        ]);
        let r = check_release(dir.path(), &front, Some(FIXED_PUBLIC_KEY));
        assert_eq!((r.downloaded, r.installable, r.install_reason.as_str()), (true, false, "bad_signature"));

        // Signed by the key in the build: a key made here, as the test cannot sign with the fixed one.
        let seed = [7u8; 32];
        let signing = ed25519_dalek::SigningKey::from_bytes(&seed);
        let public = base64::engine::general_purpose::STANDARD.encode(signing.verifying_key().to_bytes());
        let signature = {
            use ed25519_dalek::Signer;
            base64::engine::general_purpose::STANDARD.encode(signing.sign(&[SIGNATURE_CONTEXT, &manifest].concat()).to_bytes())
        };
        let front = serve(vec![
            ("/community/latest/update.json", manifest.clone()),
            ("/community/latest/update.json.sig", format!("{signature}\n").into_bytes()),
        ]);
        let r = check_release(dir.path(), &front, Some(&public));
        assert_eq!((r.downloaded, r.installable, r.install_reason.as_str()), (true, true, ""));
        let verified = r.verified_download().unwrap();
        assert_eq!(verified.version, "1.2.3");
        assert_eq!(std::fs::read(&verified.path).unwrap(), package);
        assert_eq!(verified.checksum, format!("sha256:{}", hex::encode(Sha256::digest(&package))));

        // The same release with another key in the build, and with none.
        let r = check_release(dir.path(), &front, Some(FIXED_PUBLIC_KEY));
        assert_eq!((r.installable, r.install_reason.as_str()), (false, "bad_signature"));
        let r = check_release(dir.path(), &front, None);
        assert_eq!((r.downloaded, r.installable, r.install_reason.as_str()), (true, false, "no_key"));
    }

    #[test]
    fn interactive_check_downloads_when_installable_even_if_auto_download_is_off() {
        use base64::Engine;
        use sha2::Digest;
        let dir = tempfile::tempdir().unwrap();
        let package = b"\x7fELF interactive update".to_vec();
        let base = serve(vec![("/v1.2.4/MrMorph-linux-amd64.AppImage", package.clone())]);
        let manifest = format!(
            "{{\"version\":\"1.2.4\",\"platforms\":{{\"linux-amd64\":{{\"url\":\"{base}/v1.2.4/MrMorph-linux-amd64.AppImage\",\"size\":{},\"checksum\":\"sha256:{}\"}}}}}}\n",
            package.len(),
            hex::encode(Sha256::digest(&package))
        )
        .into_bytes();
        let seed = [9u8; 32];
        let signing = ed25519_dalek::SigningKey::from_bytes(&seed);
        let public = parse_public_key(&base64::engine::general_purpose::STANDARD.encode(signing.verifying_key().to_bytes())).unwrap();
        let signature = {
            use ed25519_dalek::Signer;
            base64::engine::general_purpose::STANDARD.encode(signing.sign(&[SIGNATURE_CONTEXT, &manifest].concat()).to_bytes())
        };
        let signed_front = serve(vec![
            ("/community/latest/update.json", manifest.clone()),
            ("/community/latest/update.json.sig", format!("{signature}\n").into_bytes()),
        ]);

        // Signed + installable AppImage downloads even when background `auto_download` is false.
        let opts = Options {
            auto_download: false,
            download_if_installable: true,
            cache_dir: Some(dir.path().join("cache-signed")),
            current_version: "1.2.2".into(),
            manifest_url: format!("{signed_front}/community/latest/update.json"),
            goos: "linux".into(),
            goarch: "amd64".into(),
            package: Package::AppImage(dir.path().join("MrMorph.AppImage")),
            ..Default::default()
        };
        let r = check_with_key(&opts, Some(public)).unwrap();
        assert_eq!((r.status.as_str(), r.downloaded, r.installable, r.install_reason.as_str()), ("downloaded", true, true, ""));
        assert!(r.verified_download().is_some());

        // Non-installable package (`Package::Other`) does not download when `auto_download` is false.
        let non_pkg = Options {
            cache_dir: Some(dir.path().join("cache-other")),
            package: Package::Other,
            ..opts.clone()
        };
        let r = check_with_key(&non_pkg, Some(public)).unwrap();
        assert_eq!((r.status.as_str(), r.downloaded, r.installable, r.install_reason.as_str()), ("update_available", false, false, "package_format"));

        // Unsigned manifest does not download when `auto_download` is false.
        let unsigned_front = serve(vec![("/community/latest/update.json", manifest)]);
        let unsigned_opts = Options {
            cache_dir: Some(dir.path().join("cache-unsigned")),
            manifest_url: format!("{unsigned_front}/community/latest/update.json"),
            ..opts
        };
        let r = check_with_key(&unsigned_opts, Some(public)).unwrap();
        assert_eq!((r.status.as_str(), r.downloaded, r.installable, r.install_reason.as_str()), ("update_available", false, false, "unsigned"));
    }

    #[test]
    fn verifies_checksums() {
        let dir = std::env::temp_dir().join(format!("morph-update-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let file = dir.join("a.bin");
        std::fs::write(&file, b"hello").unwrap();
        let sum = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824";
        verify_checksum(&file, &format!("sha256:{sum}")).unwrap();
        assert!(verify_checksum(&file, &"0".repeat(64)).unwrap_err().contains("mismatch"));
        std::fs::remove_dir_all(dir).unwrap();
    }
}
