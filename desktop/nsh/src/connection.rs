//! The first launch's choice of where the Console connects: the local core built into the app, or
//! a remote console server. A fresh installation opens the Console on that choice
//! (web/console-nsh/pages/login/ConnectionChoicePage.tsx) before anything is started: the local
//! core starts only once it is chosen (`Desktop::use_local`), and a remote server never starts it.
//! What is here decides, without starting the backend, whether a launch is such a first one.
use std::path::{Path, PathBuf};

/// The backend's environment variable that names its state folder (root.go `bootstrapStateDir`).
pub const STATE_DIR_ENV: &str = "MISTER_MORPH_FILE_STATE_DIR";
/// The backend's database in its state folder (statepaths.AgentDBFilename).
const AGENT_DB: &str = "agent.db";

/// Whether this launch asks where to connect before anything starts. Not while the saved proxy
/// blocks the start (that view says why, and the next launch asks), not with a remote server
/// saved, not once local was chosen, and not where a local installation is already in use: those
/// launches go on as they always did.
pub fn needs_choice(blocked: bool, remote_saved: bool, chosen: bool, local_installed: bool) -> bool {
    !blocked && !remote_saved && !chosen && !local_installed
}

/// A saved connection choice as it counts: trimmed, none when blank.
pub fn saved_choice(value: Option<&str>) -> Option<String> {
    value.map(str::trim).filter(|v| !v.is_empty()).map(str::to_owned)
}

/// The backend's state folder when no config file names one: `MISTER_MORPH_FILE_STATE_DIR`
/// (`env_state_dir`), else `~/.morph` (pathutil.ResolveStateDir).
pub fn state_dir(env_state_dir: Option<&str>) -> PathBuf {
    match env_state_dir.map(str::trim).filter(|dir| !dir.is_empty()) {
        Some(dir) => crate::paths::expand_home(dir),
        None => crate::paths::expand_home("~/.morph"),
    }
}

/// Whether the local core has been used on this computer, by what it leaves behind: the config
/// file this launch resolved (`--config`, or the one at the default path), the default one's
/// imported copy (root.go moves it to `config.yaml.imported` once it is in agent.db), or agent.db
/// in the state folder. Any config file counts by being there, so the state folder a config file
/// could name is never needed: without one it is the environment's or `~/.morph`.
pub fn local_installed(config_path: Option<&Path>, default_config: &Path, env_state_dir: Option<&str>) -> bool {
    if config_path.is_some_and(Path::exists) || default_config.exists() {
        return true;
    }
    let mut imported = default_config.as_os_str().to_owned();
    imported.push(".imported");
    if PathBuf::from(imported).exists() {
        return true;
    }
    state_dir(env_state_dir).join(AGENT_DB).is_file()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_a_launch_with_nothing_saved_and_nothing_installed_asks() {
        assert!(needs_choice(false, false, false, false));
        // Each of them alone keeps the launch as it was.
        assert!(!needs_choice(true, false, false, false));
        assert!(!needs_choice(false, true, false, false));
        assert!(!needs_choice(false, false, true, false));
        assert!(!needs_choice(false, false, false, true));
        assert!(!needs_choice(true, true, true, true));
    }

    #[test]
    fn a_blank_choice_is_no_choice() {
        assert_eq!(saved_choice(None), None);
        assert_eq!(saved_choice(Some("")), None);
        assert_eq!(saved_choice(Some("  \n")), None);
        assert_eq!(saved_choice(Some(" local ")), Some("local".to_owned()));
    }

    #[test]
    fn the_state_folder_is_the_environments_or_the_default() {
        let home = dirs::home_dir().unwrap();
        assert_eq!(state_dir(None), home.join(".morph"));
        assert_eq!(state_dir(Some("  ")), home.join(".morph"));
        assert_eq!(state_dir(Some(" /srv/morph ")), PathBuf::from("/srv/morph"));
        assert_eq!(state_dir(Some("~/elsewhere")), home.join("elsewhere"));
    }

    #[test]
    fn a_local_installation_is_known_by_what_it_left() {
        let dir = tempfile::tempdir().unwrap();
        let state = dir.path().join("state");
        let env = state.to_str().unwrap().to_owned();
        let default = dir.path().join("home/.morph/config.yaml");
        let explicit = dir.path().join("mine.yaml");
        // Nothing anywhere: a fresh installation, also when --config names a file that is not there.
        assert!(!local_installed(None, &default, Some(&env)));
        assert!(!local_installed(Some(&explicit), &default, Some(&env)));

        // agent.db in the state folder; a folder of that name is not one.
        std::fs::create_dir_all(state.join("agent.db")).unwrap();
        assert!(!local_installed(None, &default, Some(&env)));
        std::fs::remove_dir(state.join("agent.db")).unwrap();
        std::fs::write(state.join("agent.db"), b"").unwrap();
        assert!(local_installed(None, &default, Some(&env)));
        std::fs::remove_file(state.join("agent.db")).unwrap();

        // The config file named with --config.
        std::fs::write(&explicit, "file_state_dir: /nowhere\n").unwrap();
        assert!(local_installed(Some(&explicit), &default, Some(&env)));
        assert!(!local_installed(None, &default, Some(&env)));

        // The config at the default path, as an older install kept it, or its imported copy.
        std::fs::create_dir_all(default.parent().unwrap()).unwrap();
        std::fs::write(&default, "llm:\n  model: x\n").unwrap();
        assert!(local_installed(None, &default, Some(&env)));
        std::fs::rename(&default, default.with_file_name("config.yaml.imported")).unwrap();
        assert!(local_installed(None, &default, Some(&env)));
    }
}
