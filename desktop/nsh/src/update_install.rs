//! Installs a downloaded update over the running app and starts it: the app's own updater, on the
//! person's press of "Restart to update" (`morph.desktop.installUpdate`). Nothing here runs at
//! start or on quit, but the removal of an earlier install's leftovers.
//!
//! Only a package of a signed manifest gets here (src/update.rs `Verified`), and its bytes are
//! checked against that manifest's SHA-256 again as they are read.
//!
//! - Linux AppImage (the app runs from `$APPIMAGE`): the new file is written beside the old one,
//!   marked executable and renamed over it; the new file is started.
//! - macOS (the app runs from `MrMorph.app`): the tarball is unpacked into a new folder beside the
//!   app; it must hold exactly one `.app`, with this app's bundle id, that `codesign` verifies and
//!   that is signed by the same team; the old app is moved aside and the new one moved into its
//!   place (the old one comes back if that fails); `open -n` starts it.
//!
//! Everything that can be refused is looked at before the bundled backend is stopped and before
//! anything of the running app is touched. Windows and the deb are not installed by the app.
use std::{
    ffi::{OsStr, OsString},
    fs,
    io::{Read, Seek, SeekFrom, Write},
    path::{Path, PathBuf},
    process::{Command, Stdio},
};

use sha2::{Digest, Sha256};

use crate::update::{REASON_NOT_WRITABLE, REASON_PACKAGE_FORMAT, REASON_TRANSLOCATED, Verified, parse_sha256};

/// What an install leaves beside the app starts with this: the new AppImage while it is written,
/// the folder a `.app` is unpacked into, the old `.app` moved aside. Removed at the next start.
pub const LEFTOVER_PREFIX: &str = ".mrmorph-update-";

/// What the running app is installed as.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub enum Package {
    /// A tarball's folder, the deb under `/opt`, a build from source: not replaced by the app.
    #[default]
    Other,
    /// The AppImage file the app runs from (`$APPIMAGE`).
    AppImage(PathBuf),
    /// The `.app` bundle the app runs from.
    MacApp(PathBuf),
}

impl Package {
    /// This process's package.
    pub fn running() -> Package {
        Package::detect(&crate::update::go_os(), std::env::current_exe().ok().as_deref(), |name| std::env::var_os(name))
    }

    /// The package of the app whose executable is `exe`, on `goos`, with the environment `env`.
    pub fn detect(goos: &str, exe: Option<&Path>, env: impl Fn(&str) -> Option<OsString>) -> Package {
        let Some(exe) = exe else {
            return Package::Other;
        };
        match goos {
            "linux" => {
                // The AppImage runtime sets both, and children inherit them: an app that is not
                // in the mounted image (`$APPDIR`) was only started from one.
                let (Some(file), Some(dir)) = (env("APPIMAGE"), env("APPDIR")) else {
                    return Package::Other;
                };
                let (file, dir) = (PathBuf::from(file), PathBuf::from(dir));
                if file.is_absolute() && file.is_file() && !dir.as_os_str().is_empty() && exe.starts_with(&dir) {
                    Package::AppImage(file)
                } else {
                    Package::Other
                }
            }
            "darwin" => {
                // <X>.app/Contents/MacOS/<executable>
                let app = exe.parent().and_then(Path::parent).and_then(Path::parent);
                match app {
                    Some(app)
                        if app.extension() == Some(OsStr::new("app"))
                            && exe.parent().and_then(Path::file_name) == Some(OsStr::new("MacOS"))
                            && exe.parent().and_then(Path::parent).and_then(Path::file_name) == Some(OsStr::new("Contents")) =>
                    {
                        Package::MacApp(app.to_path_buf())
                    }
                    _ => Package::Other,
                }
            }
            _ => Package::Other,
        }
    }

    /// The folder the package is in, where an install works and leaves its leftovers.
    pub fn folder(&self) -> Option<&Path> {
        match self {
            Package::AppImage(path) | Package::MacApp(path) => path.parent(),
            Package::Other => None,
        }
    }

    /// Why this package cannot be replaced by the release's file named `asset`, or `None`.
    pub fn block(&self, goos: &str, asset: &str) -> Option<&'static str> {
        match (goos, self) {
            ("linux", Package::AppImage(_)) if asset.ends_with(".AppImage") => {}
            ("darwin", Package::MacApp(app)) if asset.ends_with(".tar.gz") => {
                // Gatekeeper runs an app that was not moved out of its download folder from a
                // read-only copy somewhere else: replacing that copy updates nothing.
                if app.components().any(|part| part.as_os_str() == "AppTranslocation") {
                    return Some(REASON_TRANSLOCATED);
                }
            }
            _ => return Some(REASON_PACKAGE_FORMAT),
        }
        match self.folder() {
            Some(folder) if is_writable(folder) => None,
            _ => Some(REASON_NOT_WRITABLE),
        }
    }
}

/// Whether this user can make and rename files in `dir`.
pub fn is_writable(dir: &Path) -> bool {
    if !dir.is_dir() {
        return false;
    }
    #[cfg(unix)]
    {
        use std::os::unix::ffi::OsStrExt;
        let Ok(path) = std::ffi::CString::new(dir.as_os_str().as_bytes()) else {
            return false;
        };
        // SAFETY: `path` is a NUL-terminated string that lives through the call.
        unsafe { libc::access(path.as_ptr(), libc::W_OK | libc::X_OK) == 0 }
    }
    #[cfg(not(unix))]
    {
        fs::metadata(dir).map(|meta| !meta.permissions().readonly()).unwrap_or(false)
    }
}

/// Removes what an earlier install left beside the app; how many entries went.
pub fn clean_leftovers(package: &Package) -> usize {
    let Some(folder) = package.folder() else {
        return 0;
    };
    let Ok(entries) = fs::read_dir(folder) else {
        return 0;
    };
    let mut removed = 0;
    for entry in entries.flatten() {
        if !entry.file_name().to_string_lossy().starts_with(LEFTOVER_PREFIX) {
            continue;
        }
        let path = entry.path();
        // Not through a link: only what is in this folder is ours.
        let is_dir = entry.file_type().map(|kind| kind.is_dir()).unwrap_or(false);
        let gone = if is_dir { fs::remove_dir_all(&path) } else { fs::remove_file(&path) };
        if gone.is_ok() {
            removed += 1;
        }
    }
    removed
}

/// macOS code signing, as the install asks it: a seam, so the unpack and the swap are tested
/// without `codesign`.
pub trait CodeSign {
    /// `codesign --verify --deep --strict`.
    fn verify(&self, app: &Path) -> Result<(), String>;
    /// The Team ID the app is signed by; an error for an app signed by none (ad hoc).
    fn team_id(&self, app: &Path) -> Result<String, String>;
}

/// `/usr/bin/codesign`.
pub struct SystemCodeSign;

impl CodeSign for SystemCodeSign {
    fn verify(&self, app: &Path) -> Result<(), String> {
        let output = Command::new("/usr/bin/codesign")
            .args(["--verify", "--deep", "--strict"])
            .arg(app)
            .stdin(Stdio::null())
            .output()
            .map_err(|e| format!("run codesign: {e}"))?;
        if output.status.success() {
            return Ok(());
        }
        Err(format!("codesign does not verify the new app: {}", String::from_utf8_lossy(&output.stderr).trim()))
    }

    fn team_id(&self, app: &Path) -> Result<String, String> {
        let output = Command::new("/usr/bin/codesign")
            .args(["-d", "--verbose=4"])
            .arg(app)
            .stdin(Stdio::null())
            .output()
            .map_err(|e| format!("run codesign: {e}"))?;
        if !output.status.success() {
            return Err(format!("codesign cannot read {}: {}", app.display(), String::from_utf8_lossy(&output.stderr).trim()));
        }
        // The description goes to stderr.
        parse_team_id(&String::from_utf8_lossy(&output.stderr)).ok_or_else(|| format!("{} is not signed by a team", app.display()))
    }
}

/// `TeamIdentifier=ABCDE12345` of `codesign -d --verbose`; none for `not set` (an ad hoc signature).
pub fn parse_team_id(description: &str) -> Option<String> {
    let team = description.lines().find_map(|line| line.trim().strip_prefix("TeamIdentifier="))?.trim();
    (!team.is_empty() && team != "not set").then(|| team.to_owned())
}

/// `CFBundleIdentifier` of an app's `Contents/Info.plist` (the XML form our packaging writes).
pub fn bundle_id(app: &Path) -> Result<String, String> {
    let path = app.join("Contents").join("Info.plist");
    let text = fs::read_to_string(&path).map_err(|e| format!("read {}: {e}", path.display()))?;
    let id = text
        .split_once("<key>CFBundleIdentifier</key>")
        .and_then(|(_, rest)| rest.split_once("<string>"))
        .and_then(|(between, rest)| between.trim().is_empty().then_some(rest))
        .and_then(|rest| rest.split_once("</string>"))
        .map(|(id, _)| id.trim().to_owned())
        .unwrap_or_default();
    if id.is_empty() { Err(format!("{} names no bundle id", path.display())) } else { Ok(id) }
}

/// A name for this install's files beside the app: no two installs share one.
fn leftover_name(suffix: &str) -> String {
    let nanos = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_nanos()).unwrap_or(0);
    format!("{LEFTOVER_PREFIX}{}-{nanos:x}{suffix}", std::process::id())
}

/// A new package, checked and ready beside the running one. Nothing of the running app has
/// changed yet; dropping it without `swap` removes what it wrote.
#[derive(Debug)]
pub struct Staged {
    kind: StagedKind,
    done: bool,
}

#[derive(Debug)]
enum StagedKind {
    /// `new` is the new AppImage beside `target`.
    AppImage { target: PathBuf, new: PathBuf },
    /// `new` is the unpacked app in `folder`, beside `target`.
    MacApp { target: PathBuf, folder: PathBuf, new: PathBuf },
}

impl Drop for Staged {
    fn drop(&mut self) {
        if self.done {
            return;
        }
        match &self.kind {
            StagedKind::AppImage { new, .. } => {
                let _ = fs::remove_file(new);
            }
            StagedKind::MacApp { folder, .. } => {
                let _ = fs::remove_dir_all(folder);
            }
        }
    }
}

/// Reads the downloaded package, checks it and puts it beside the running `package`.
pub fn prepare(package: &Package, update: &Verified, codesign: &dyn CodeSign) -> Result<Staged, String> {
    let want = parse_sha256(&update.checksum)?;
    let folder = package.folder().ok_or("this app is not installed as a package it can replace")?;
    if !is_writable(folder) {
        return Err(format!("{} is not writable", folder.display()));
    }
    let mut source = fs::File::open(&update.path).map_err(|e| format!("open the downloaded update {}: {e}", update.path.display()))?;
    match package {
        Package::AppImage(target) => {
            let new = folder.join(leftover_name(".AppImage"));
            let staged = Staged { kind: StagedKind::AppImage { target: target.clone(), new: new.clone() }, done: false };
            write_app_image(&mut source, &new, &want, target)?;
            Ok(staged)
        }
        Package::MacApp(target) => {
            // The file is hashed and then unpacked through the one open handle.
            if sha256_of(&mut source)? != want {
                return Err("the downloaded update does not match the signed manifest's checksum".to_owned());
            }
            source.seek(SeekFrom::Start(0)).map_err(|e| format!("read the downloaded update: {e}"))?;
            let work = folder.join(leftover_name(""));
            fs::create_dir(&work).map_err(|e| format!("create {}: {e}", work.display()))?;
            // From here a failure removes the folder (Drop).
            let mut staged = Staged { kind: StagedKind::MacApp { target: target.clone(), folder: work.clone(), new: PathBuf::new() }, done: false };
            let unpacked = work.join("new");
            fs::create_dir(&unpacked).map_err(|e| format!("create {}: {e}", unpacked.display()))?;
            unpack_tar_gz(source, &unpacked)?;
            let new = single_app(&unpacked)?;
            let (ours, theirs) = (bundle_id(target)?, bundle_id(&new)?);
            if ours != theirs {
                return Err(format!("the update's app is {theirs:?}, not {ours:?}"));
            }
            codesign.verify(&new)?;
            let (our_team, their_team) = (codesign.team_id(target)?, codesign.team_id(&new)?);
            if our_team != their_team {
                return Err(format!("the update is signed by team {their_team}, this app by {our_team}"));
            }
            if let StagedKind::MacApp { new: slot, .. } = &mut staged.kind {
                *slot = new;
            }
            Ok(staged)
        }
        Package::Other => Err("this app is not installed as a package it can replace".to_owned()),
    }
}

fn sha256_of(file: &mut fs::File) -> Result<Vec<u8>, String> {
    let mut hasher = Sha256::new();
    let mut buf = vec![0u8; 64 * 1024];
    loop {
        let n = file.read(&mut buf).map_err(|e| format!("read the downloaded update: {e}"))?;
        if n == 0 {
            return Ok(hasher.finalize().to_vec());
        }
        hasher.update(&buf[..n]);
    }
}

/// Copies the downloaded AppImage to `new`, executable as `target` is, and checks the bytes
/// written against the signed checksum. `new` is removed by the caller's `Staged` on an error.
fn write_app_image(source: &mut fs::File, new: &Path, want: &[u8], target: &Path) -> Result<(), String> {
    let mut options = fs::OpenOptions::new();
    options.write(true).create_new(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        options.mode(0o700);
    }
    let mut out = options.open(new).map_err(|e| format!("create {}: {e}", new.display()))?;
    let mut hasher = Sha256::new();
    let mut buf = vec![0u8; 64 * 1024];
    let mut first = true;
    loop {
        let n = source.read(&mut buf).map_err(|e| format!("read the downloaded update: {e}"))?;
        if n == 0 {
            break;
        }
        // An AppImage is an ELF executable with the image after it.
        if first && !buf[..n].starts_with(b"\x7fELF") {
            return Err("the downloaded update is not an AppImage".to_owned());
        }
        first = false;
        hasher.update(&buf[..n]);
        out.write_all(&buf[..n]).map_err(|e| format!("write {}: {e}", new.display()))?;
    }
    if first {
        return Err("the downloaded update is empty".to_owned());
    }
    if hasher.finalize().as_slice() != want {
        return Err("the downloaded update does not match the signed manifest's checksum".to_owned());
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        // The old file's mode, and executable whatever that was.
        let mode = fs::metadata(target).map(|meta| meta.permissions().mode() & 0o777).unwrap_or(0o755) | 0o111;
        out.set_permissions(fs::Permissions::from_mode(mode)).map_err(|e| format!("mark {} executable: {e}", new.display()))?;
    }
    #[cfg(not(unix))]
    let _ = target;
    out.sync_all().map_err(|e| format!("write {}: {e}", new.display()))
}

/// Unpacks a `.tar.gz` into `dst`. An entry that would land outside `dst` stops it. AppleDouble
/// files (`._name`, which macOS's tar writes for extended attributes) are left out: as files
/// they would be in no seal of the app's signature.
fn unpack_tar_gz(source: fs::File, dst: &Path) -> Result<(), String> {
    let mut archive = tar::Archive::new(flate2::read::GzDecoder::new(source));
    archive.set_preserve_permissions(true);
    for entry in archive.entries().map_err(|e| format!("read the update's archive: {e}"))? {
        let mut entry = entry.map_err(|e| format!("read the update's archive: {e}"))?;
        let path = entry.path().map_err(|e| format!("read the update's archive: {e}"))?.into_owned();
        if path.file_name().is_some_and(|name| name.to_string_lossy().starts_with("._")) {
            continue;
        }
        match entry.unpack_in(dst) {
            Ok(true) => {}
            Ok(false) => return Err(format!("the update's archive has an entry outside it: {}", path.display())),
            Err(e) => return Err(format!("unpack {}: {e}", path.display())),
        }
    }
    Ok(())
}

/// The one `.app` an unpacked update holds; anything else beside it is refused.
fn single_app(unpacked: &Path) -> Result<PathBuf, String> {
    let mut entries = Vec::new();
    for entry in fs::read_dir(unpacked).map_err(|e| format!("read the unpacked update: {e}"))? {
        entries.push(entry.map_err(|e| format!("read the unpacked update: {e}"))?);
    }
    let names = || entries.iter().map(|e| e.file_name().to_string_lossy().into_owned()).collect::<Vec<_>>().join(", ");
    match entries.as_slice() {
        [only]
            if only.path().extension() == Some(OsStr::new("app"))
                && only.file_type().map(|kind| kind.is_dir()).unwrap_or(false) =>
        {
            Ok(only.path())
        }
        [] => Err("the update's archive is empty".to_owned()),
        _ => Err(format!("the update's archive must hold exactly one .app, and holds: {}", names())),
    }
}

/// How the new app is started once it is in place.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Relaunch {
    pub program: PathBuf,
    pub args: Vec<OsString>,
    /// Start it without what the AppImage runtime put in this process's environment.
    pub clean_appimage_env: bool,
}

impl Relaunch {
    /// Starts the new app, on its own: it outlives this process.
    pub fn spawn(&self) -> Result<(), String> {
        let mut command = Command::new(&self.program);
        command.args(&self.args).stdin(Stdio::null()).stdout(Stdio::null()).stderr(Stdio::null());
        if self.clean_appimage_env {
            command.env_clear().envs(crate::backend::child_env(std::env::vars_os().collect()));
        }
        #[cfg(unix)]
        {
            use std::os::unix::process::CommandExt;
            command.process_group(0);
        }
        command.spawn().map(|_| ()).map_err(|e| format!("start {}: {e}", self.program.display()))
    }
}

impl Staged {
    /// Puts the new package in the running one's place. On an error the running app is where it
    /// was, and what was staged is removed.
    pub fn swap(mut self) -> Result<Relaunch, String> {
        let relaunch = self.place()?;
        self.done = true;
        if let StagedKind::MacApp { folder, .. } = &self.kind {
            let _ = fs::remove_dir_all(folder);
        }
        Ok(relaunch)
    }

    fn place(&self) -> Result<Relaunch, String> {
        match &self.kind {
            StagedKind::AppImage { target, new } => {
                fs::rename(new, target).map_err(|e| format!("replace {}: {e}", target.display()))?;
                Ok(Relaunch { program: target.clone(), args: Vec::new(), clean_appimage_env: true })
            }
            StagedKind::MacApp { target, new, .. } => {
                // The old app stays, beside its place, until the new one is there. It is removed
                // at the new app's start (clean_leftovers), not here: this process still runs it.
                let parent = target.parent().ok_or("the app has no folder")?;
                let old = parent.join(leftover_name(".old"));
                fs::rename(target, &old).map_err(|e| format!("move {} aside: {e}", target.display()))?;
                if let Err(err) = fs::rename(new, target) {
                    return match fs::rename(&old, target) {
                        Ok(()) => Err(format!("move the new app into place: {err}")),
                        Err(back) => Err(format!(
                            "move the new app into place: {err}; and the old app could not be put back ({back}): it is at {}",
                            old.display()
                        )),
                    };
                }
                Ok(Relaunch {
                    program: PathBuf::from("/usr/bin/open"),
                    args: vec![OsString::from("-n"), target.clone().into_os_string()],
                    clean_appimage_env: false,
                })
            }
        }
    }
}

/// An install that did not happen.
#[derive(Debug, PartialEq, Eq)]
pub struct InstallError {
    pub message: String,
    /// The bundled backend was stopped before it failed: the caller starts it again.
    pub backend_stopped: bool,
}

/// The whole install: check and stage the package, stop the bundled backend (as quitting does),
/// swap. The backend is stopped only once nothing but the swap's renames can still fail.
pub fn install(
    package: &Package,
    update: &Verified,
    codesign: &dyn CodeSign,
    stop_backend: impl FnOnce(),
) -> Result<Relaunch, InstallError> {
    let staged = prepare(package, update, codesign).map_err(|message| InstallError { message, backend_stopped: false })?;
    stop_backend();
    staged.swap().map_err(|message| InstallError { message, backend_stopped: true })
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::{cell::RefCell, collections::HashMap};

    fn sha256_hex(bytes: &[u8]) -> String {
        hex::encode(Sha256::digest(bytes))
    }

    fn env(pairs: &[(&str, &Path)]) -> impl Fn(&str) -> Option<OsString> {
        let map: HashMap<String, OsString> = pairs.iter().map(|(k, v)| ((*k).to_owned(), v.as_os_str().to_owned())).collect();
        move |name| map.get(name).cloned()
    }

    /// A downloaded file in its own folder, and the `Verified` naming it with its real checksum.
    fn download(dir: &Path, name: &str, bytes: &[u8]) -> Verified {
        let cache = dir.join("cache");
        fs::create_dir_all(&cache).unwrap();
        let path = cache.join(name);
        fs::write(&path, bytes).unwrap();
        Verified { version: "1.2.3".into(), path, checksum: format!("sha256:{}", sha256_hex(bytes)) }
    }

    fn leftovers(folder: &Path) -> Vec<String> {
        let mut names: Vec<String> = fs::read_dir(folder)
            .unwrap()
            .flatten()
            .map(|e| e.file_name().to_string_lossy().into_owned())
            .filter(|name| name.starts_with(LEFTOVER_PREFIX))
            .collect();
        names.sort();
        names
    }

    #[cfg(unix)]
    fn mode(path: &Path) -> u32 {
        use std::os::unix::fs::PermissionsExt;
        fs::metadata(path).unwrap().permissions().mode() & 0o777
    }

    #[cfg(unix)]
    fn chmod(path: &Path, mode: u32) {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(path, fs::Permissions::from_mode(mode)).unwrap();
    }

    /// Whether this user is refused by permission bits at all (root is not).
    #[cfg(unix)]
    fn permissions_apply() -> bool {
        // SAFETY: no arguments, no state.
        unsafe { libc::geteuid() != 0 }
    }

    struct FakeCodeSign {
        verify: Result<(), String>,
        /// Team by the app's folder name's parent kind: the running app's, the new one's.
        running_team: Option<&'static str>,
        new_team: Option<&'static str>,
        running: PathBuf,
        calls: RefCell<Vec<String>>,
    }

    impl FakeCodeSign {
        fn new(running: &Path) -> FakeCodeSign {
            FakeCodeSign {
                verify: Ok(()),
                running_team: Some("TEAM123456"),
                new_team: Some("TEAM123456"),
                running: running.to_path_buf(),
                calls: RefCell::new(Vec::new()),
            }
        }
    }

    impl CodeSign for FakeCodeSign {
        fn verify(&self, app: &Path) -> Result<(), String> {
            assert_ne!(app, self.running, "the new app is the one verified");
            self.calls.borrow_mut().push("verify".to_owned());
            self.verify.clone()
        }

        fn team_id(&self, app: &Path) -> Result<String, String> {
            let team = if app == self.running { self.running_team } else { self.new_team };
            self.calls.borrow_mut().push("team".to_owned());
            team.map(str::to_owned).ok_or_else(|| format!("{} is not signed by a team", app.display()))
        }
    }

    #[test]
    fn detects_the_running_package() {
        let dir = tempfile::tempdir().unwrap();
        let image = dir.path().join("MrMorph-linux-amd64.AppImage");
        fs::write(&image, b"x").unwrap();
        let mount = dir.path().join("mount");
        let exe = mount.join("usr/bin/MrMorph");
        let found = Package::detect("linux", Some(&exe), env(&[("APPIMAGE", &image), ("APPDIR", &mount)]));
        assert_eq!(found, Package::AppImage(image.clone()));
        // Started from an AppImage (a terminal that is one), not in it: its variables are inherited.
        let outside = dir.path().join("opt/mistermorph/MrMorph");
        assert_eq!(Package::detect("linux", Some(&outside), env(&[("APPIMAGE", &image), ("APPDIR", &mount)])), Package::Other);
        assert_eq!(Package::detect("linux", Some(&exe), env(&[])), Package::Other);
        assert_eq!(Package::detect("linux", Some(&exe), env(&[("APPIMAGE", &image)])), Package::Other);
        let gone = dir.path().join("gone.AppImage");
        assert_eq!(Package::detect("linux", Some(&exe), env(&[("APPIMAGE", &gone), ("APPDIR", &mount)])), Package::Other);
        assert_eq!(Package::detect("linux", None, env(&[("APPIMAGE", &image), ("APPDIR", &mount)])), Package::Other);

        let app = Path::new("/Applications/MrMorph.app");
        assert_eq!(Package::detect("darwin", Some(&app.join("Contents/MacOS/MrMorph")), env(&[])), Package::MacApp(app.to_path_buf()));
        assert_eq!(Package::detect("darwin", Some(Path::new("/usr/local/bin/MrMorph")), env(&[])), Package::Other);
        assert_eq!(Package::detect("darwin", Some(Path::new("/x/MrMorph.app/Other/MacOS/MrMorph")), env(&[])), Package::Other);
        assert_eq!(Package::detect("windows", Some(Path::new("C:/MrMorph/MrMorph.exe")), env(&[])), Package::Other);
        assert_eq!(Package::Other.folder(), None);
    }

    #[test]
    fn says_why_a_package_is_not_replaced() {
        let dir = tempfile::tempdir().unwrap();
        let image = Package::AppImage(dir.path().join("MrMorph.AppImage"));
        assert_eq!(image.block("linux", "MrMorph-linux-amd64.AppImage"), None);
        // The release's Linux file must be the AppImage; the tarball's folder is not installed over.
        assert_eq!(image.block("linux", "MrMorph-linux-amd64.tar.gz"), Some(REASON_PACKAGE_FORMAT));
        assert_eq!(Package::Other.block("linux", "MrMorph-linux-amd64.AppImage"), Some(REASON_PACKAGE_FORMAT));
        assert_eq!(image.block("darwin", "MrMorph-darwin-arm64.tar.gz"), Some(REASON_PACKAGE_FORMAT));

        let app = Package::MacApp(dir.path().join("MrMorph.app"));
        assert_eq!(app.block("darwin", "MrMorph-darwin-arm64.tar.gz"), None);
        assert_eq!(app.block("darwin", "MrMorph-darwin-arm64.dmg"), Some(REASON_PACKAGE_FORMAT));
        assert_eq!(Package::Other.block("darwin", "MrMorph-darwin-arm64.tar.gz"), Some(REASON_PACKAGE_FORMAT));
        let translocated =
            Package::MacApp(PathBuf::from("/private/var/folders/ab/T/AppTranslocation/1B2C-3D4E/d/MrMorph.app"));
        assert_eq!(translocated.block("darwin", "MrMorph-darwin-arm64.tar.gz"), Some(REASON_TRANSLOCATED));

        let missing = Package::AppImage(dir.path().join("no-such-folder/MrMorph.AppImage"));
        assert_eq!(missing.block("linux", "MrMorph-linux-amd64.AppImage"), Some(REASON_NOT_WRITABLE));
    }

    #[cfg(unix)]
    #[test]
    fn a_folder_that_is_not_writable_is_not_installed_into() {
        if !permissions_apply() {
            return;
        }
        let dir = tempfile::tempdir().unwrap();
        let locked = dir.path().join("opt");
        fs::create_dir(&locked).unwrap();
        let target = locked.join("MrMorph.AppImage");
        fs::write(&target, b"\x7fELF old").unwrap();
        chmod(&locked, 0o555);
        let package = Package::AppImage(target.clone());
        assert_eq!(package.block("linux", "MrMorph-linux-amd64.AppImage"), Some(REASON_NOT_WRITABLE));
        let update = download(dir.path(), "MrMorph-linux-amd64.AppImage", b"\x7fELF new");
        let err = prepare(&package, &update, &FakeCodeSign::new(&target)).unwrap_err();
        chmod(&locked, 0o755);
        assert!(err.contains("is not writable"), "{err}");
        assert_eq!(fs::read(&target).unwrap(), b"\x7fELF old");
    }

    #[test]
    fn replaces_an_app_image() {
        let dir = tempfile::tempdir().unwrap();
        let folder = dir.path().join("Applications");
        fs::create_dir(&folder).unwrap();
        let target = folder.join("MrMorph-linux-amd64.AppImage");
        fs::write(&target, b"\x7fELF old").unwrap();
        #[cfg(unix)]
        chmod(&target, 0o644);
        let package = Package::AppImage(target.clone());
        let update = download(dir.path(), "MrMorph-linux-amd64.AppImage", b"\x7fELF new image");

        let stopped = RefCell::new(Vec::new());
        let relaunch = install(&package, &update, &FakeCodeSign::new(&target), || {
            // The backend stops once the new file is ready and before the old one is touched.
            stopped.borrow_mut().push((fs::read(&target).unwrap(), leftovers(&folder).len()));
        })
        .unwrap();
        assert_eq!(*stopped.borrow(), vec![(b"\x7fELF old".to_vec(), 1)]);
        assert_eq!(fs::read(&target).unwrap(), b"\x7fELF new image");
        // Executable, whatever the old file was.
        #[cfg(unix)]
        assert_eq!(mode(&target), 0o755);
        assert_eq!(relaunch, Relaunch { program: target.clone(), args: Vec::new(), clean_appimage_env: true });
        assert!(leftovers(&folder).is_empty());
        // The download stays in the cache.
        assert!(update.path.exists());
    }

    #[test]
    fn an_app_image_that_fails_a_check_changes_nothing() {
        let dir = tempfile::tempdir().unwrap();
        let folder = dir.path().join("Applications");
        fs::create_dir(&folder).unwrap();
        let target = folder.join("MrMorph.AppImage");
        fs::write(&target, b"\x7fELF old").unwrap();
        let package = Package::AppImage(target.clone());
        let attempt = |update: &Verified| {
            let stopped = RefCell::new(false);
            let err = install(&package, update, &FakeCodeSign::new(&target), || *stopped.borrow_mut() = true).unwrap_err();
            // Refused before the backend is stopped, the old file as it was, nothing left beside it.
            assert!(!err.backend_stopped && !*stopped.borrow());
            assert_eq!(fs::read(&target).unwrap(), b"\x7fELF old");
            assert!(leftovers(&folder).is_empty(), "{:?}", leftovers(&folder));
            err.message
        };

        // The file changed after it was downloaded and checked.
        let update = download(dir.path(), "a.AppImage", b"\x7fELF new");
        fs::write(&update.path, b"\x7fELF other").unwrap();
        assert!(attempt(&update).contains("does not match the signed manifest's checksum"));

        let update = download(dir.path(), "b.AppImage", b"#!/bin/sh\necho no\n");
        assert!(attempt(&update).contains("is not an AppImage"));
        let update = download(dir.path(), "c.AppImage", b"");
        assert!(attempt(&update).contains("is empty"));

        let mut update = download(dir.path(), "d.AppImage", b"\x7fELF new");
        update.checksum = "sha256:abcd".to_owned();
        assert!(attempt(&update).contains("invalid update checksum length"));
        let mut update = download(dir.path(), "e.AppImage", b"\x7fELF new");
        update.path = dir.path().join("cache/gone.AppImage");
        assert!(attempt(&update).contains("open the downloaded update"));

        let other = install(&Package::Other, &download(dir.path(), "f.AppImage", b"\x7fELF new"), &FakeCodeSign::new(&target), || {});
        assert!(other.unwrap_err().message.contains("not installed as a package it can replace"));
    }

    const BUNDLE_ID: &str = "com.mistermorph";

    fn info_plist(bundle_id: &str) -> String {
        format!(
            "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<plist version=\"1.0\">\n<dict>\n  <key>CFBundleExecutable</key>\n  <string>MrMorph</string>\n  <key>CFBundleIdentifier</key>\n  <string>{bundle_id}</string>\n</dict>\n</plist>\n"
        )
    }

    /// An app bundle on disk: its plist, an executable and the bundled backend.
    fn make_app(app: &Path, bundle_id: &str, marker: &str) {
        fs::create_dir_all(app.join("Contents/MacOS")).unwrap();
        fs::write(app.join("Contents/Info.plist"), info_plist(bundle_id)).unwrap();
        fs::write(app.join("Contents/MacOS/MrMorph"), marker).unwrap();
        fs::write(app.join("Contents/MacOS/morph"), "backend").unwrap();
        #[cfg(unix)]
        chmod(&app.join("Contents/MacOS/MrMorph"), 0o755);
    }

    /// A release tarball: `entries` are (path, content); a path ending in `/` is a directory.
    fn tar_gz(entries: &[(&str, &str)]) -> Vec<u8> {
        let mut builder = tar::Builder::new(flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast()));
        for (path, content) in entries {
            let mut header = tar::Header::new_gnu();
            if path.ends_with('/') {
                header.set_entry_type(tar::EntryType::Directory);
                header.set_mode(0o755);
                header.set_size(0);
                header.set_cksum();
                builder.append_data(&mut header, path, std::io::empty()).unwrap();
            } else {
                header.set_mode(if path.contains("/MacOS/") { 0o755 } else { 0o644 });
                header.set_size(content.len() as u64);
                header.set_cksum();
                builder.append_data(&mut header, path, content.as_bytes()).unwrap();
            }
        }
        builder.into_inner().unwrap().finish().unwrap()
    }

    fn app_tarball(name: &str, bundle_id: &str, marker: &str) -> Vec<u8> {
        let plist = info_plist(bundle_id);
        tar_gz(&[
            (&format!("{name}/"), ""),
            (&format!("{name}/Contents/"), ""),
            (&format!("{name}/Contents/Info.plist"), &plist),
            (&format!("{name}/Contents/MacOS/"), ""),
            (&format!("{name}/Contents/MacOS/MrMorph"), marker),
            (&format!("{name}/Contents/MacOS/morph"), "new backend"),
            // What macOS's tar writes for a file's extended attributes.
            (&format!("{name}/Contents/MacOS/._MrMorph"), "appledouble"),
        ])
    }

    struct MacFixture {
        _dir: tempfile::TempDir,
        root: PathBuf,
        folder: PathBuf,
        target: PathBuf,
        package: Package,
    }

    fn mac_fixture() -> MacFixture {
        let dir = tempfile::tempdir().unwrap();
        let root = dir.path().to_path_buf();
        let folder = root.join("Applications");
        let target = folder.join("MrMorph.app");
        make_app(&target, BUNDLE_ID, "old shell");
        MacFixture { _dir: dir, root, folder, package: Package::MacApp(target.clone()), target }
    }

    fn shell_of(app: &Path) -> String {
        fs::read_to_string(app.join("Contents/MacOS/MrMorph")).unwrap()
    }

    #[test]
    fn unpacks_and_swaps_a_mac_app() {
        let fx = mac_fixture();
        let update = download(&fx.root, "MrMorph-darwin-arm64.tar.gz", &app_tarball("MrMorph.app", BUNDLE_ID, "new shell"));
        let codesign = FakeCodeSign::new(&fx.target);
        let seen = RefCell::new(Vec::new());
        let relaunch = install(&fx.package, &update, &codesign, || {
            // At the backend's stop the new app is unpacked and checked, the old one untouched.
            seen.borrow_mut().push((shell_of(&fx.target), codesign.calls.borrow().clone()));
        })
        .unwrap();
        assert_eq!(*seen.borrow(), vec![("old shell".to_owned(), vec!["verify".to_owned(), "team".to_owned(), "team".to_owned()])]);

        assert_eq!(shell_of(&fx.target), "new shell");
        assert_eq!(fs::read_to_string(fx.target.join("Contents/MacOS/morph")).unwrap(), "new backend");
        #[cfg(unix)]
        assert_eq!(mode(&fx.target.join("Contents/MacOS/MrMorph")), 0o755);
        assert!(!fx.target.join("Contents/MacOS/._MrMorph").exists(), "AppleDouble files are left out");
        assert_eq!(
            relaunch,
            Relaunch {
                program: PathBuf::from("/usr/bin/open"),
                args: vec![OsString::from("-n"), fx.target.clone().into_os_string()],
                clean_appimage_env: false
            }
        );

        // The old app is kept beside the new one, and goes at the next start.
        let left = leftovers(&fx.folder);
        assert_eq!(left.len(), 1, "{left:?}");
        assert!(left[0].ends_with(".old"));
        assert_eq!(shell_of(&fx.folder.join(&left[0])), "old shell");
        assert_eq!(clean_leftovers(&fx.package), 1);
        assert!(leftovers(&fx.folder).is_empty());
        assert_eq!(shell_of(&fx.target), "new shell");
    }

    #[test]
    fn a_mac_update_that_fails_a_check_changes_nothing() {
        let fx = mac_fixture();
        let attempt = |update: &Verified, codesign: &FakeCodeSign| {
            let stopped = RefCell::new(false);
            let err = install(&fx.package, update, codesign, || *stopped.borrow_mut() = true).unwrap_err();
            assert!(!err.backend_stopped && !*stopped.borrow());
            assert_eq!(shell_of(&fx.target), "old shell");
            assert!(leftovers(&fx.folder).is_empty(), "{:?}", leftovers(&fx.folder));
            err.message
        };
        let good = app_tarball("MrMorph.app", BUNDLE_ID, "new shell");
        let ok = FakeCodeSign::new(&fx.target);

        let update = download(&fx.root, "changed.tar.gz", &good);
        fs::write(&update.path, app_tarball("MrMorph.app", BUNDLE_ID, "other shell")).unwrap();
        assert!(attempt(&update, &ok).contains("does not match the signed manifest's checksum"));
        assert!(ok.calls.borrow().is_empty(), "nothing is unpacked or asked of codesign before the checksum");

        let update = download(&fx.root, "other-id.tar.gz", &app_tarball("MrMorph.app", "com.example.other", "x"));
        assert!(attempt(&update, &ok).contains("\"com.example.other\", not \"com.mistermorph\""));

        let two = tar_gz(&[
            ("MrMorph.app/", ""),
            ("MrMorph.app/Contents/", ""),
            ("MrMorph.app/Contents/Info.plist", &info_plist(BUNDLE_ID)),
            ("Other.app/", ""),
            ("Other.app/Contents/", ""),
            ("Other.app/Contents/Info.plist", &info_plist(BUNDLE_ID)),
        ]);
        assert!(attempt(&download(&fx.root, "two.tar.gz", &two), &ok).contains("exactly one .app"));
        let beside = tar_gz(&[("MrMorph.app/", ""), ("MrMorph.app/Contents/", ""), ("install.sh", "#!/bin/sh\n")]);
        assert!(attempt(&download(&fx.root, "beside.tar.gz", &beside), &ok).contains("exactly one .app"));
        let folder = tar_gz(&[("MrMorph-x86_64.AppDir/", ""), ("MrMorph-x86_64.AppDir/AppRun", "x")]);
        assert!(attempt(&download(&fx.root, "appdir.tar.gz", &folder), &ok).contains("exactly one .app"));
        assert!(attempt(&download(&fx.root, "empty.tar.gz", &tar_gz(&[])), &ok).contains("archive is empty"));
        assert!(attempt(&download(&fx.root, "junk.tar.gz", b"not an archive"), &ok).contains("read the update's archive"));
        let no_plist = tar_gz(&[("MrMorph.app/", ""), ("MrMorph.app/Contents/", "")]);
        assert!(attempt(&download(&fx.root, "no-plist.tar.gz", &no_plist), &ok).contains("Info.plist"));

        let update = download(&fx.root, "good.tar.gz", &good);
        let unverified = FakeCodeSign { verify: Err("codesign does not verify the new app: a sealed resource is missing".into()), ..FakeCodeSign::new(&fx.target) };
        assert!(attempt(&update, &unverified).contains("a sealed resource is missing"));
        let other_team = FakeCodeSign { new_team: Some("OTHER98765"), ..FakeCodeSign::new(&fx.target) };
        assert_eq!(attempt(&update, &other_team), "the update is signed by team OTHER98765, this app by TEAM123456");
        // An ad hoc signature names no team: neither side passes for the other.
        let ad_hoc = FakeCodeSign { new_team: None, ..FakeCodeSign::new(&fx.target) };
        assert!(attempt(&update, &ad_hoc).contains("is not signed by a team"));
        let both_ad_hoc = FakeCodeSign { new_team: None, running_team: None, ..FakeCodeSign::new(&fx.target) };
        assert!(attempt(&update, &both_ad_hoc).contains("is not signed by a team"));
    }

    #[test]
    fn an_archive_entry_outside_the_folder_is_refused() {
        let fx = mac_fixture();
        // tar's builder refuses `..` in a path, so the name is written into the header as bytes.
        let mut builder = tar::Builder::new(flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast()));
        let mut header = tar::Header::new_gnu();
        let name = b"../escaped.txt";
        header.as_old_mut().name[..name.len()].copy_from_slice(name);
        header.set_mode(0o644);
        header.set_size(1);
        header.set_cksum();
        builder.append(&header, &b"x"[..]).unwrap();
        let bytes = builder.into_inner().unwrap().finish().unwrap();
        let update = download(&fx.root, "escape.tar.gz", &bytes);
        let err = install(&fx.package, &update, &FakeCodeSign::new(&fx.target), || {}).unwrap_err();
        assert!(err.message.contains("an entry outside it"), "{}", err.message);
        assert!(!fx.folder.join("escaped.txt").exists());
        assert!(leftovers(&fx.folder).is_empty());
        assert_eq!(shell_of(&fx.target), "old shell");
    }

    #[cfg(unix)]
    #[test]
    fn a_failed_second_rename_puts_the_old_app_back() {
        let fx = mac_fixture();
        let update = download(&fx.root, "MrMorph-darwin-arm64.tar.gz", &app_tarball("MrMorph.app", BUNDLE_ID, "new shell"));
        let staged = prepare(&fx.package, &update, &FakeCodeSign::new(&fx.target)).unwrap();
        // The new app goes away between the checks and the swap: the second rename has nothing
        // to move, as when it is refused.
        let StagedKind::MacApp { new, .. } = &staged.kind else { panic!("a mac app is staged") };
        fs::remove_dir_all(new).unwrap();
        let err = staged.swap().unwrap_err();
        assert!(err.starts_with("move the new app into place:"), "{err}");
        assert!(!err.contains("could not be put back"), "{err}");
        assert_eq!(shell_of(&fx.target), "old shell");
        assert!(leftovers(&fx.folder).is_empty(), "{:?}", leftovers(&fx.folder));
    }

    #[test]
    fn install_reports_a_failed_swap_after_the_backend_stopped() {
        let fx = mac_fixture();
        let update = download(&fx.root, "MrMorph-darwin-arm64.tar.gz", &app_tarball("MrMorph.app", BUNDLE_ID, "new shell"));
        // The running app is gone when the backend has stopped: the first rename fails.
        let moved = fx.folder.join("Moved.app");
        let err = install(&fx.package, &update, &FakeCodeSign::new(&fx.target), || fs::rename(&fx.target, &moved).unwrap()).unwrap_err();
        assert!(err.backend_stopped);
        assert!(err.message.contains("aside"), "{}", err.message);
        assert_eq!(shell_of(&moved), "old shell");
        assert!(leftovers(&fx.folder).is_empty(), "{:?}", leftovers(&fx.folder));
    }

    #[test]
    fn removes_an_earlier_installs_leftovers() {
        let dir = tempfile::tempdir().unwrap();
        let folder = dir.path().join("Applications");
        fs::create_dir(&folder).unwrap();
        let target = folder.join("MrMorph.AppImage");
        fs::write(&target, b"app").unwrap();
        fs::write(folder.join(format!("{LEFTOVER_PREFIX}12-ab.AppImage")), b"half written").unwrap();
        make_app(&folder.join(format!("{LEFTOVER_PREFIX}12-cd.old")), BUNDLE_ID, "old shell");
        fs::create_dir_all(folder.join(format!("{LEFTOVER_PREFIX}12-ef/new/MrMorph.app"))).unwrap();
        fs::write(folder.join("notes.txt"), b"mine").unwrap();
        fs::create_dir(folder.join(".mrmorph")).unwrap();

        assert_eq!(clean_leftovers(&Package::AppImage(target.clone())), 3);
        let mut left: Vec<String> = fs::read_dir(&folder).unwrap().flatten().map(|e| e.file_name().to_string_lossy().into_owned()).collect();
        left.sort();
        assert_eq!(left, [".mrmorph", "MrMorph.AppImage", "notes.txt"]);
        assert_eq!(clean_leftovers(&Package::AppImage(target)), 0);
        assert_eq!(clean_leftovers(&Package::Other), 0);
    }

    #[test]
    fn reads_team_ids_and_bundle_ids() {
        let description = "Executable=/Applications/MrMorph.app/Contents/MacOS/MrMorph\nIdentifier=com.mistermorph\nAuthority=Developer ID Application: Example (ABCDE12345)\nTeamIdentifier=ABCDE12345\nSealed Resources version=2 rules=13 files=1\n";
        assert_eq!(parse_team_id(description).as_deref(), Some("ABCDE12345"));
        assert_eq!(parse_team_id("Signature=adhoc\nTeamIdentifier=not set\n"), None);
        assert_eq!(parse_team_id("Identifier=com.mistermorph\n"), None);

        let dir = tempfile::tempdir().unwrap();
        let app = dir.path().join("MrMorph.app");
        make_app(&app, BUNDLE_ID, "x");
        assert_eq!(bundle_id(&app).unwrap(), BUNDLE_ID);
        fs::write(app.join("Contents/Info.plist"), "<plist><dict><key>CFBundleName</key><string>MrMorph</string></dict></plist>").unwrap();
        assert!(bundle_id(&app).unwrap_err().contains("names no bundle id"));
        // The id is the string right after its key, not a later one.
        fs::write(
            app.join("Contents/Info.plist"),
            "<dict><key>CFBundleIdentifier</key><true/><key>CFBundleName</key><string>com.mistermorph</string></dict>",
        )
        .unwrap();
        assert!(bundle_id(&app).unwrap_err().contains("names no bundle id"));
    }

    #[cfg(unix)]
    #[test]
    fn starts_the_new_app_on_its_own() {
        let dir = tempfile::tempdir().unwrap();
        let mark = dir.path().join("started");
        let script = dir.path().join("MrMorph.AppImage");
        fs::write(&script, format!("#!/bin/sh\nprintf '%s' \"$1\" > '{}'\n", mark.display())).unwrap();
        chmod(&script, 0o755);
        Relaunch { program: script, args: vec![OsString::from("-n")], clean_appimage_env: true }.spawn().unwrap();
        for _ in 0..200 {
            if fs::read_to_string(&mark).is_ok_and(|text| text == "-n") {
                return;
            }
            std::thread::sleep(std::time::Duration::from_millis(25));
        }
        panic!("the new app was not started");
    }
}
