//! The nsh runtime's features the app builds with.
//!
//! `Cargo.toml` turns the defaults of nsh's platform crate off (`nsh-platform-linux` on Linux,
//! `nsh-platform-gpui` on macOS and Windows), so a part nsh moves behind a new default feature is
//! silently left out of the app. nsh 0.6.0 did that with `net`: every fetch of the Console failed
//! ("this host has no network stack") and the app never logged in, while every headless and
//! browser test passed. Each default feature must be named in `Cargo.toml` or be left out here,
//! with the reason.

use std::collections::BTreeSet;
use std::path::{Path, PathBuf};

/// Default features of `nsh-platform-gpui` the app does without, and why.
const GPUI_LEFT_OUT: &[(&str, &str)] = &[("updater", "src/update.rs is the app's own updater")];

/// Default features of `nsh-platform-linux` the app does without, and why.
const LINUX_LEFT_OUT: &[(&str, &str)] = &[
    ("updater", "src/update.rs is the app's own updater"),
    ("sound", "the Console plays no nsh Sound: replies play on the app's own player (src/speaker.rs)"),
];

const GPUI_TARGET: &str = r#"cfg(not(target_os = "linux"))"#;
const LINUX_TARGET: &str = r#"cfg(target_os = "linux")"#;

fn manifest(path: &Path) -> toml::Table {
    let text = std::fs::read_to_string(path).unwrap_or_else(|err| panic!("read {}: {err}", path.display()));
    text.parse().unwrap_or_else(|err| panic!("parse {}: {err}", path.display()))
}

fn strings(value: Option<&toml::Value>) -> BTreeSet<String> {
    value
        .and_then(toml::Value::as_array)
        .map(|items| items.iter().filter_map(|item| item.as_str().map(str::to_owned)).collect())
        .unwrap_or_default()
}

fn names(left_out: &[(&str, &str)]) -> BTreeSet<String> {
    left_out.iter().map(|(name, _)| (*name).to_owned()).collect()
}

/// The features `Cargo.toml` builds `name` with on `target`, its defaults turned off.
fn enabled(app: &toml::Table, target: &str, name: &str) -> BTreeSet<String> {
    let dep = app
        .get("target")
        .and_then(|t| t.get(target))
        .and_then(|t| t.get("dependencies"))
        .and_then(|d| d.get(name))
        .unwrap_or_else(|| panic!("Cargo.toml must define [target.'{target}'.dependencies].{name}"));
    assert_eq!(
        dep.get("default-features").and_then(toml::Value::as_bool),
        Some(false),
        "Cargo.toml no longer turns {name}'s defaults off: drop this test or turn them off again"
    );
    strings(dep.get("features"))
}

fn check_feature_set(name: &str, enabled: &BTreeSet<String>, defaults: &BTreeSet<String>, left_out: &BTreeSet<String>) {
    assert!(!defaults.is_empty(), "{name} has no default features: read its manifest again");
    let missing: Vec<&String> = defaults.iter().filter(|f| !enabled.contains(*f) && !left_out.contains(*f)).collect();
    assert!(
        missing.is_empty(),
        "{name}'s default features {missing:?} are not built: add them to its features in Cargo.toml, \
         or to its left-out list in tests/nsh_features.rs with the reason"
    );
    let both: Vec<&String> = enabled.intersection(left_out).collect();
    assert!(both.is_empty(), "{name}: {both:?} are both built and left out: take them out of one");
    let stale: Vec<&String> = left_out.difference(defaults).collect();
    assert!(stale.is_empty(), "{name}: {stale:?} are left out and no longer default features: take them out of the list");
}

/// Where Cargo unpacked the `nsh-platform-linux` this app builds with: beside `nsh-engine`, whose
/// own build says where it is (`CARGO_MANIFEST_DIR` is this app's, so the registry is looked up).
fn linux_runtime_manifest(root: &Path) -> Option<PathBuf> {
    let lock = manifest(&root.join("Cargo.lock"));
    let version = lock["package"]
        .as_array()?
        .iter()
        .find(|p| p.get("name").and_then(toml::Value::as_str) == Some("nsh-platform-linux"))?
        .get("version")?
        .as_str()?
        .to_owned();
    let home = std::env::var_os("CARGO_HOME").map(PathBuf::from).or_else(|| dirs_home().map(|h| h.join(".cargo")))?;
    let sources = std::fs::read_dir(home.join("registry/src")).ok()?;
    sources
        .flatten()
        .map(|index| index.path().join(format!("nsh-platform-linux-{version}/Cargo.toml")))
        .find(|path| path.exists())
}

fn dirs_home() -> Option<PathBuf> {
    std::env::var_os("HOME").map(PathBuf::from)
}

#[test]
fn builds_every_default_runtime_feature_it_does_not_leave_out() {
    let root = Path::new(env!("CARGO_MANIFEST_DIR"));
    let app = manifest(&root.join("Cargo.toml"));
    assert!(
        app["dependencies"].get("nsh-platform-gpui").is_none() && app["dependencies"].get("nsh-platform-linux").is_none(),
        "the platform crates are per target: Linux builds no GPUI, macOS and Windows no GTK"
    );

    // macOS and Windows: the copy `[patch.crates-io]` builds in place of the published crate.
    let gpui = manifest(&root.join("vendor/nsh-platform-gpui/Cargo.toml"));
    let gpui_enabled = enabled(&app, GPUI_TARGET, "nsh-platform-gpui");
    check_feature_set("nsh-platform-gpui", &gpui_enabled, &strings(gpui["features"].get("default")), &names(GPUI_LEFT_OUT));

    // Linux: the published crate, read where this build has it.
    let linux_enabled = enabled(&app, LINUX_TARGET, "nsh-platform-linux");
    if cfg!(target_os = "linux") {
        let path = linux_runtime_manifest(root).expect("nsh-platform-linux's manifest in Cargo's registry");
        let linux = manifest(&path);
        check_feature_set("nsh-platform-linux", &linux_enabled, &strings(linux["features"].get("default")), &names(LINUX_LEFT_OUT));
    }

    // A plugin's canvas is a web view inside the window on every system: `webview` is no default
    // feature of the Linux crate, so the check above does not ask for it.
    for (name, set) in [("nsh-platform-gpui", &gpui_enabled), ("nsh-platform-linux", &linux_enabled)] {
        assert!(set.contains("webview"), "{name} must be built with `webview`");
    }
    // What the Console may import is the same on every system.
    let only_gpui: Vec<&String> = gpui_enabled.difference(&linux_enabled).collect();
    assert!(only_gpui.is_empty(), "built on macOS and Windows and not on Linux: {only_gpui:?}");
}
