//! FT352 probe: the app's side of the share extension's hand-over, as an nshm.
//!
//! nsh 0.10.1's packaged iOS runner gives an app no way to answer its own `host.call` (see
//! `../../README.md`), so the reader is a native module the app's JS imports instead:
//!
//! ```ts
//! import { ShareProbe } from "morph-share-probe";
//! const shares = JSON.parse(await ShareProbe.pending()); // [{ id, files: [], text?, subject? }]
//! await ShareProbe.release(shares[0].id);
//! ```
//!
//! `lib/mobileHost.ts` answers `morph.share.pending` and `morph.share.release` with it when the
//! host channel does not, so the console's receiving side is the one the Android app uses. It
//! only reads and deletes staged text: it sends nothing, and opens or fetches no link.
//!
//! All the rules are in [`store`], which is tested without an iOS SDK. What is here was not
//! compiled for iOS where it was written (no SDK on that machine): the probe build is its check.

mod store;

use std::path::PathBuf;

use nsh_core::prelude::*;

/// The same string as in `../ShareViewController.swift` and in both targets' App Group
/// entitlement.
#[cfg(target_os = "ios")]
const APP_GROUP: &str = "group.com.mistermorph.console";

/// Where the extension stages shares, or `None`: not on iOS, or the app has no App Group
/// container (the entitlement is missing, or the profile does not grant the group).
#[cfg(target_os = "ios")]
fn shared_dir() -> Option<PathBuf> {
    use objc2_foundation::{NSFileManager, NSString};

    let manager = NSFileManager::defaultManager();
    let url = manager.containerURLForSecurityApplicationGroupIdentifier(&NSString::from_str(APP_GROUP))?;
    let path = url.path()?;
    Some(PathBuf::from(path.to_string()).join("shared"))
}

#[cfg(not(target_os = "ios"))]
fn shared_dir() -> Option<PathBuf> {
    None
}

fn now_ms() -> u64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|since| since.as_millis() as u64)
        .unwrap_or(0)
}

/// The shares the extension staged for the app.
#[module]
pub(crate) struct ShareProbe;

#[module]
impl ShareProbe {
    /// Resolves with the shares that wait, oldest first, as JSON text:
    /// `[{ "id", "files": [], "text"?, "subject"? }]`. Asking takes nothing. `"[]"` when nothing
    /// waits, and when there is no App Group container.
    pub(crate) async fn pending() -> String {
        let shares = match shared_dir() {
            Some(dir) => store::pending(&dir, now_ms()),
            None => Vec::new(),
        };
        store::to_json(&shares)
    }

    /// Lets the share `id` go: its staged text is deleted. Resolves with whether there was one;
    /// anything that is not a share's id does nothing.
    pub(crate) async fn release(id: String) -> bool {
        match shared_dir() {
            Some(dir) => store::release(&dir, &id),
            None => false,
        }
    }
}

/// The set the app imports from `morph-share-probe`.
#[native_module("morph-share-probe")]
fn native(registry: &mut Registry) {
    registry.module::<ShareProbe>();
}
