//! Standalone Linux GTK3 + WebKitGTK 4.1 companion window for MisterMorph plugin canvases.
//! Driven over stdio JSON-lines IPC so `MrMorph` stays free of GTK/WebKit dependencies.

mod gtk_webview;
mod protocol;

use std::{
    io::{self, BufReader},
    process::ExitCode,
};

#[cfg(target_os = "linux")]
fn set_parent_death_signal() {
    unsafe {
        libc::prctl(libc::PR_SET_PDEATHSIG, libc::SIGTERM);
    }
}

#[cfg(not(target_os = "linux"))]
fn set_parent_death_signal() {}

fn main() -> ExitCode {
    set_parent_death_signal();
    let devtools = std::env::var("MISTERMORPH_WEBVIEW_DEVTOOLS").is_ok_and(|v| v == "1");
    let stdin = BufReader::new(io::stdin());
    let stdout = Box::new(io::stdout());
    gtk_webview::run_with_sonames(&gtk_webview::DEFAULT_SONAMES, stdin, stdout, devtools)
}
