//! The nsh runtime's features the app builds with.
//!
//! `Cargo.toml` turns `nsh-platform-gpui`'s default features off, so a part nsh moves behind a new
//! default feature is silently left out of the app. nsh 0.6.0 did that with `net`: every fetch of
//! the Console failed ("this host has no network stack") and the app never logged in, while every
//! headless and browser test passed. Each default feature must be named in `Cargo.toml` or be in
//! `LEFT_OUT`, with the reason.

use std::collections::BTreeSet;
use std::path::Path;

/// Default features of `nsh-platform-gpui` the app does without on this target, and why.
const LEFT_OUT: &[(&str, &str)] = &[
    #[cfg(not(any(target_os = "macos", windows)))]
    (
        "webview",
        "Linux uses the standalone morph-webview companion window instead of linking GTK/WebKit into MrMorph",
    ),
    ("updater", "src/update.rs is the app's own updater"),
];

const MACOS_WINDOWS_TARGET: &str = r#"cfg(any(target_os = "macos", windows))"#;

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

fn check_feature_set(enabled: &BTreeSet<String>, defaults: &BTreeSet<String>, left_out: &BTreeSet<String>, label: &str) {
    let missing: Vec<&String> = defaults.iter().filter(|name| !enabled.contains(*name) && !left_out.contains(*name)).collect();
    assert!(
        missing.is_empty(),
        "{label}: nsh-platform-gpui's default features {missing:?} are not built: add them to its features in Cargo.toml, \
         or to LEFT_OUT in tests/nsh_features.rs with the reason"
    );

    let both: Vec<&String> = enabled.intersection(left_out).collect();
    assert!(both.is_empty(), "{label}: {both:?} are both built and in LEFT_OUT: take them out of one");
    let stale: Vec<&String> = left_out.difference(defaults).collect();
    assert!(stale.is_empty(), "{label}: {stale:?} in LEFT_OUT are no longer default features: take them out of LEFT_OUT");
}

#[test]
fn builds_every_default_runtime_feature_it_does_not_leave_out() {
    let root = Path::new(env!("CARGO_MANIFEST_DIR"));
    let app = manifest(&root.join("Cargo.toml"));
    // The copy `[patch.crates-io]` builds in place of the published crate.
    let runtime = manifest(&root.join("vendor/nsh-platform-gpui/Cargo.toml"));

    let shared_dep = &app["dependencies"]["nsh-platform-gpui"];
    assert_eq!(
        shared_dep.get("default-features").and_then(toml::Value::as_bool),
        Some(false),
        "Cargo.toml no longer turns nsh-platform-gpui's defaults off: drop this test or turn them off again"
    );
    let shared_enabled = strings(shared_dep.get("features"));
    let defaults = strings(runtime["features"].get("default"));
    assert!(!defaults.is_empty(), "nsh-platform-gpui has no default features: read its manifest again");

    let target_dep = app
        .get("target")
        .and_then(|t| t.get(MACOS_WINDOWS_TARGET))
        .and_then(|t| t.get("dependencies"))
        .and_then(|d| d.get("nsh-platform-gpui"))
        .unwrap_or_else(|| {
            panic!("Cargo.toml must define [target.'{MACOS_WINDOWS_TARGET}'.dependencies].nsh-platform-gpui")
        });
    assert_eq!(
        target_dep.get("default-features").and_then(toml::Value::as_bool),
        Some(false),
        "target-gated nsh-platform-gpui must also set default-features = false"
    );
    let target_enabled = strings(target_dep.get("features"));

    // Verify this host target's effective feature set against LEFT_OUT.
    let enabled = if cfg!(any(target_os = "macos", windows)) {
        shared_enabled.union(&target_enabled).cloned().collect()
    } else {
        shared_enabled.clone()
    };
    let left_out: BTreeSet<String> = LEFT_OUT.iter().map(|(name, _)| (*name).to_owned()).collect();
    check_feature_set(&enabled, &defaults, &left_out, "current target");

    // Always verify both manifest configurations regardless of which OS runs this test:
    // Linux (shared) omits `webview` and `updater`, while macOS/Windows enables `webview` and
    // carries every shared feature too.
    assert!(
        !shared_enabled.contains("webview"),
        "shared [dependencies].nsh-platform-gpui must not enable webview so Linux stays GTK/WebKit-free"
    );
    assert!(
        target_enabled.contains("webview"),
        "[target.'{MACOS_WINDOWS_TARGET}'.dependencies].nsh-platform-gpui must enable webview"
    );
    let dropped_on_macos_win: Vec<&String> = shared_enabled.difference(&target_enabled).collect();
    assert!(
        dropped_on_macos_win.is_empty(),
        "macOS/Windows target entry must carry all shared features too; missing {dropped_on_macos_win:?}"
    );
    let macos_win_left_out: BTreeSet<String> = ["updater".to_owned()].into_iter().collect();
    check_feature_set(&target_enabled, &defaults, &macos_win_left_out, "macos/windows target");
}
