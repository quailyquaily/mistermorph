//! The speaker in the desktop app, for a voice conversation's replies: the `morph.audio.*` calls
//! of web/console-nsh/lib/platform.ts (`audioPlayback`; the browser's side is host.js).
//!
//! As the microphone's recorder is (src/voice.rs), the player is the system's: PipeWire's
//! `pw-play`, PulseAudio's `paplay` or ALSA's `aplay`, one run of it for each clip, so a clip has
//! ended when its player has. The player reads the clip from a file rather than from a pipe: all
//! three take any file they know that way, whatever their version. The clips are kept as the
//! recordings are, in a directory of the app's alone: made at the first clip under a random name,
//! open to the user only (0700), each file created anew (0600) and removed when its clip ends.
//! That is Linux only for now: elsewhere, or without any of them, a clip answers [`NO_PLAYER`].
//!
//! Replies come a sentence or two at a time and play back to back, so a clip must start soon: the
//! players are asked for a short buffer. On PipeWire 1.6 `pw-play` takes about 25 ms more than
//! the clip lasts that way (55 ms without, and `aplay` about 100 ms).
use std::{
    ffi::OsString,
    io::{Read, Write},
    path::{Path, PathBuf},
    process::{Child, Command, Stdio},
    sync::{Arc, Mutex, mpsc},
    time::Duration,
};

use base64::Engine;
use serde_json::{Value, json};

use crate::voice::{create_private, die_with_app, is_executable, make_private_dir};

/// Why the app cannot play a clip (`morph.audio.play`'s `error`): no player program.
pub const NO_PLAYER: &str = "unsupported";
/// What a clip's `play` answers when it was stopped, or another clip took its place.
pub const STOPPED: &str = "stopped";

/// The start of the clips' directory's name.
const DIR_PREFIX: &str = "mistermorph-audio-";
/// How often a clip's thread looks whether its player has ended.
const POLL: Duration = Duration::from_millis(5);

/// A program that plays a sound file and exits when it has.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Program {
    PwPlay,
    Paplay,
    Aplay,
}

impl Program {
    /// In order of preference: PipeWire, then PulseAudio, then ALSA.
    const ALL: [Program; 3] = [Program::PwPlay, Program::Paplay, Program::Aplay];

    fn name(self) -> &'static str {
        match self {
            Program::PwPlay => "pw-play",
            Program::Paplay => "paplay",
            Program::Aplay => "aplay",
        }
    }

    /// Its arguments to play the file `clip`, with a short buffer where it can be asked for one.
    fn args(self, clip: &Path) -> Vec<OsString> {
        let flags: &[&str] = match self {
            Program::PwPlay => &["--latency", "20ms"],
            Program::Paplay => &["--latency-msec=20"],
            Program::Aplay => &["-q"],
        };
        let mut args: Vec<OsString> = flags.iter().map(OsString::from).collect();
        args.push(clip.as_os_str().to_owned());
        args
    }
}

/// The player to use: the first of [`Program::ALL`] in `path` (a `PATH` value). None off Linux.
pub fn find_program(path: Option<&std::ffi::OsStr>) -> Option<(Program, PathBuf)> {
    if !cfg!(target_os = "linux") {
        return None;
    }
    let dirs: Vec<PathBuf> = std::env::split_paths(path?).collect();
    Program::ALL
        .into_iter()
        .find_map(|program| dirs.iter().map(|dir| dir.join(program.name())).find(|file| is_executable(file)).map(|file| (program, file)))
}

fn system_program() -> Option<(Program, PathBuf)> {
    find_program(std::env::var_os("PATH").as_deref())
}

type Locate = Arc<dyn Fn() -> Option<(Program, PathBuf)> + Send + Sync>;

/// The app's speaker: one clip at a time.
pub struct Speaker {
    parent: PathBuf,
    locate: Locate,
    state: Mutex<State>,
}

struct State {
    /// The clips' directory, once made; removed with everything in it when dropped.
    dir: Option<tempfile::TempDir>,
    next: u64,
    /// The clip that plays.
    clip: Option<Clip>,
    /// The app is quitting: nothing plays any more.
    closed: bool,
}

struct Clip {
    id: u64,
    child: Child,
    file: PathBuf,
    /// Tells the clip's `play` that it was stopped.
    stopped: mpsc::Sender<()>,
}

impl State {
    /// Stops the clip that plays, waiting for its player to go, and removes its file.
    fn stop(&mut self) {
        if let Some(mut clip) = self.clip.take() {
            let _ = clip.child.kill();
            let _ = clip.child.wait();
            let _ = std::fs::remove_file(&clip.file);
            let _ = clip.stopped.send(());
        }
    }
}

fn failed(error: impl Into<String>) -> Value {
    json!({ "ok": false, "error": error.into() })
}

impl Speaker {
    /// Clips go in a private directory the speaker makes in `parent` when it first plays.
    pub fn new(parent: PathBuf) -> Speaker {
        Speaker::with_program(parent, Arc::new(system_program))
    }

    /// As [`Speaker::new`], playing with the program `locate` finds when a clip starts.
    fn with_program(parent: PathBuf, locate: Locate) -> Speaker {
        Speaker { parent, locate, state: Mutex::new(State { dir: None, next: 0, clip: None, closed: false }) }
    }

    fn state(&self) -> std::sync::MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(|e| e.into_inner())
    }

    /// `morph.audio.play`: plays the clip `data` holds (a sound file's bytes in base64), stopping
    /// the one that plays, and returns when it is over: `{ ok: true }` when it played to its end,
    /// else `{ ok: false, error }` with `error` [`STOPPED`] (stopped, or another clip came),
    /// [`NO_PLAYER`], or what went wrong.
    ///
    /// It waits for the clip, so it is called from a thread of the clip's own. That thread starts
    /// the player and outlives it, as the player's parent-death signal needs (src/voice.rs).
    pub fn play(&self, data: &str) -> Value {
        let Some((program, exe)) = (self.locate)() else {
            return failed(NO_PLAYER);
        };
        let Ok(bytes) = base64::engine::general_purpose::STANDARD.decode(data.trim()) else {
            return failed("the clip cannot be decoded");
        };
        if bytes.is_empty() {
            return failed("the clip is empty");
        }
        let (id, stopped) = match self.begin(program, &exe, &bytes) {
            Ok(begun) => begun,
            Err(answer) => return answer,
        };
        loop {
            // Stopped, here or by the clip that came next: its player and its file are gone.
            if stopped.recv_timeout(POLL).is_ok() {
                return failed(STOPPED);
            }
            let mut state = self.state();
            let Some(clip) = state.clip.as_mut().filter(|clip| clip.id == id) else {
                return failed(STOPPED);
            };
            let status = match clip.child.try_wait() {
                Ok(None) => continue,
                Ok(Some(status)) => Ok(status),
                Err(err) => Err(err),
            };
            let Some(mut clip) = state.clip.take() else {
                return failed("failed");
            };
            drop(state);
            let _ = std::fs::remove_file(&clip.file);
            return match status {
                Ok(status) if status.success() => json!({ "ok": true }),
                Ok(status) => {
                    let said = said(&mut clip.child);
                    failed(if said.is_empty() { format!("{} exited ({status})", program.name()) } else { format!("{}: {said}", program.name()) })
                }
                Err(err) => {
                    let _ = clip.child.kill();
                    let _ = clip.child.wait();
                    failed(format!("{}: {err}", program.name()))
                }
            };
        }
    }

    /// Takes the speaker for a new clip: stops the one that plays, writes the new one to a file
    /// of its own and starts its player. Returns the clip's number and where it hears of a stop.
    fn begin(&self, program: Program, exe: &Path, bytes: &[u8]) -> Result<(u64, mpsc::Receiver<()>), Value> {
        let mut state = self.state();
        if state.closed {
            return Err(failed(STOPPED));
        }
        state.stop();
        let cannot_keep = |err: std::io::Error| failed(format!("cannot keep the clip: {err}"));
        if state.dir.is_none() {
            state.dir = Some(make_private_dir(&self.parent, DIR_PREFIX).map_err(cannot_keep)?);
        }
        let dir = state.dir.as_ref().map(|dir| dir.path().to_owned()).unwrap_or_default();
        state.next += 1;
        let id = state.next;
        // No extension: the players tell what a file is from its first bytes.
        let file = dir.join(format!("clip-{id}"));
        if let Err(err) = create_private(&file).and_then(|mut out| out.write_all(bytes)) {
            let _ = std::fs::remove_file(&file);
            return Err(cannot_keep(err));
        }
        let mut command = Command::new(exe);
        command.args(program.args(&file)).stdin(Stdio::null()).stdout(Stdio::null()).stderr(Stdio::piped());
        die_with_app(&mut command);
        let child = match command.spawn() {
            Ok(child) => child,
            Err(err) => {
                let _ = std::fs::remove_file(&file);
                return Err(failed(format!("{}: {err}", program.name())));
            }
        };
        let (tx, rx) = mpsc::channel();
        state.clip = Some(Clip { id, child, file, stopped: tx });
        Ok((id, rx))
    }

    /// `morph.audio.stop`: stops the clip that plays; its `play` answers [`STOPPED`].
    pub fn stop(&self) {
        self.state().stop();
    }

    /// Before the app quits: stops the clip that plays, removes the clips, and plays no more.
    pub fn shutdown(&self) {
        let mut state = self.state();
        state.closed = true;
        state.stop();
        if let Some(dir) = state.dir.take() {
            let _ = dir.close();
        }
    }
}

impl Drop for Speaker {
    fn drop(&mut self) {
        self.state().stop();
    }
}

/// The last line a player that has ended wrote to its standard error, trimmed (at most 300
/// characters).
fn said(child: &mut Child) -> String {
    let mut text = String::new();
    if let Some(mut stderr) = child.stderr.take() {
        let _ = stderr.read_to_string(&mut text);
    }
    let line = text.lines().map(str::trim).rfind(|line| !line.is_empty()).unwrap_or("");
    line.chars().take(300).collect()
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::Instant;

    fn scratch(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("mm-speaker-test-{}-{name}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        dir
    }

    fn clip(bytes: &[u8]) -> String {
        base64::engine::general_purpose::STANDARD.encode(bytes)
    }

    /// The directories in `parent` the speaker made (named as it names them).
    fn made_dirs(parent: &Path) -> Vec<PathBuf> {
        let mut dirs: Vec<PathBuf> = std::fs::read_dir(parent)
            .unwrap()
            .map(|entry| entry.unwrap().path())
            .filter(|path| path.file_name().unwrap().to_string_lossy().starts_with(DIR_PREFIX))
            .collect();
        dirs.sort();
        dirs
    }

    #[cfg(unix)]
    fn mode(path: &Path) -> u32 {
        use std::os::unix::fs::PermissionsExt;
        std::fs::symlink_metadata(path).unwrap().permissions().mode() & 0o777
    }

    /// A player for the tests, standing in for `aplay`: it writes the file it is given, and that
    /// file's mode, into `played` next to itself, then "plays" as long as the clip's text says:
    /// `long` until it is killed, `bad` not at all (it says why and fails), anything else 0.1 s.
    #[cfg(target_os = "linux")]
    fn fake_player(dir: &Path) -> Locate {
        use std::os::unix::fs::PermissionsExt;
        let bin = dir.join("bin");
        std::fs::create_dir_all(&bin).unwrap();
        let exe = bin.join("aplay");
        let body = concat!(
            "for a; do clip=$a; done\n",
            "here=$(dirname \"$0\")\n",
            "what=$(cat \"$clip\")\n",
            "echo \"$clip $(stat -c %a \"$clip\") $what\" >> \"$here/played\"\n",
            "case $what in\n",
            "  bad) echo 'aplay: no such device' >&2; exit 1;;\n",
            "  long) while :; do sleep 0.02; done;;\n",
            "  *) sleep 0.1;;\n",
            "esac\n",
        );
        std::fs::write(&exe, format!("#!/bin/sh\n{body}")).unwrap();
        std::fs::set_permissions(&exe, std::fs::Permissions::from_mode(0o755)).unwrap();
        Arc::new(move || Some((Program::Aplay, exe.clone())))
    }

    /// What the stand-in player played so far: a line for each clip.
    fn played(dir: &Path) -> Vec<String> {
        std::fs::read_to_string(dir.join("bin/played")).unwrap_or_default().lines().map(str::to_owned).collect()
    }

    /// Plays `text` as a clip on a thread of its own; the answer comes on the channel.
    fn play_on_thread(speaker: &Arc<Speaker>, text: &'static str) -> mpsc::Receiver<Value> {
        let (tx, rx) = mpsc::channel();
        let speaker = speaker.clone();
        std::thread::spawn(move || tx.send(speaker.play(&clip(text.as_bytes()))).unwrap());
        rx
    }

    fn wait_for(what: &str, done: impl Fn() -> bool) {
        let deadline = Instant::now() + Duration::from_secs(5);
        while !done() {
            assert!(Instant::now() < deadline, "{what}");
            std::thread::sleep(Duration::from_millis(5));
        }
    }

    #[test]
    fn players_play_the_file() {
        let clip = Path::new("/tmp/clip-1");
        for program in Program::ALL {
            assert_eq!(program.args(clip).last().unwrap(), "/tmp/clip-1");
        }
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn the_first_player_found_wins() {
        use std::os::unix::fs::PermissionsExt;
        let dir = scratch("path");
        let (a, b) = (dir.join("a"), dir.join("b"));
        std::fs::create_dir_all(&a).unwrap();
        std::fs::create_dir_all(&b).unwrap();
        let path = std::env::join_paths([&a, &b]).unwrap();
        assert_eq!(find_program(Some(&path)), None);
        assert_eq!(find_program(None), None);
        std::fs::write(a.join("aplay"), b"").unwrap();
        assert_eq!(find_program(Some(&path)), None);
        std::fs::set_permissions(a.join("aplay"), std::fs::Permissions::from_mode(0o755)).unwrap();
        assert_eq!(find_program(Some(&path)), Some((Program::Aplay, a.join("aplay"))));
        // PipeWire before ALSA, wherever it is on the path.
        std::fs::write(b.join("pw-play"), b"").unwrap();
        std::fs::set_permissions(b.join("pw-play"), std::fs::Permissions::from_mode(0o755)).unwrap();
        assert_eq!(find_program(Some(&path)), Some((Program::PwPlay, b.join("pw-play"))));
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn a_clip_answers_when_it_has_played_and_leaves_no_file() {
        let dir = scratch("play");
        let parent = dir.join("tmp");
        std::fs::create_dir_all(&parent).unwrap();
        unsafe {
            libc::umask(0o022);
        }
        let speaker = Speaker::with_program(parent.clone(), fake_player(&dir));
        let began = Instant::now();
        assert_eq!(speaker.play(&clip(b"one")), json!({ "ok": true }));
        // Not before the player ended.
        assert!(began.elapsed() >= Duration::from_millis(100), "{:?}", began.elapsed());
        let made = made_dirs(&parent);
        assert_eq!(made.len(), 1, "{made:?}");
        assert_eq!(mode(&made[0]), 0o700);
        // The player got a file of the user's alone in that directory, with the clip in it.
        assert_eq!(played(&dir), [format!("{} 600 one", made[0].join("clip-1").display())]);
        assert_eq!(std::fs::read_dir(&made[0]).unwrap().count(), 0);
        // The next clip goes in the same directory, under a name of its own.
        assert_eq!(speaker.play(&clip(b"two")), json!({ "ok": true }));
        assert_eq!(made_dirs(&parent), made);
        assert_eq!(played(&dir)[1], format!("{} 600 two", made[0].join("clip-2").display()));
        // A player that fails says why.
        assert_eq!(speaker.play(&clip(b"bad")), json!({ "ok": false, "error": "aplay: aplay: no such device" }));
        assert_eq!(std::fs::read_dir(&made[0]).unwrap().count(), 0);
        // Quitting removes the directory; nothing plays after it.
        speaker.shutdown();
        assert!(made_dirs(&parent).is_empty());
        assert_eq!(speaker.play(&clip(b"three")), json!({ "ok": false, "error": STOPPED }));
        assert_eq!(played(&dir).len(), 3);
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn a_stopped_or_replaced_clip_answers_stopped() {
        let dir = scratch("stop");
        let parent = dir.join("tmp");
        std::fs::create_dir_all(&parent).unwrap();
        let speaker = Arc::new(Speaker::with_program(parent.clone(), fake_player(&dir)));
        let stopped = json!({ "ok": false, "error": STOPPED });
        // Stopping with nothing playing does nothing.
        speaker.stop();
        let first = play_on_thread(&speaker, "long");
        wait_for("the first clip plays", || played(&dir).len() == 1);
        assert!(first.try_recv().is_err(), "it still plays");
        // Another clip takes its place: the first answers, the second plays.
        let second = play_on_thread(&speaker, "long");
        assert_eq!(first.recv_timeout(Duration::from_secs(5)).unwrap(), stopped);
        wait_for("the second clip plays", || played(&dir).len() == 2);
        assert!(second.try_recv().is_err(), "it still plays");
        speaker.stop();
        assert_eq!(second.recv_timeout(Duration::from_secs(5)).unwrap(), stopped);
        let made = made_dirs(&parent);
        assert_eq!(std::fs::read_dir(&made[0]).unwrap().count(), 0, "the stopped clips are gone");
        // The speaker plays again after a stop.
        assert_eq!(speaker.play(&clip(b"one")), json!({ "ok": true }));
        // Quitting stops the clip that plays.
        let last = play_on_thread(&speaker, "long");
        wait_for("the last clip plays", || played(&dir).len() == 4);
        speaker.shutdown();
        assert_eq!(last.recv_timeout(Duration::from_secs(5)).unwrap(), stopped);
        assert!(made_dirs(&parent).is_empty());
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn a_clip_never_goes_through_a_planted_link() {
        use std::os::unix::fs::symlink;
        let dir = scratch("planted");
        let parent = dir.join("tmp");
        std::fs::create_dir_all(&parent).unwrap();
        // Someone else planted a directory named as ours start, with a link where a clip would go.
        let victim = dir.join("victim.txt");
        std::fs::write(&victim, b"keep me").unwrap();
        let planted = parent.join(format!("{DIR_PREFIX}{}", std::process::id()));
        std::fs::create_dir_all(&planted).unwrap();
        symlink(&victim, planted.join("clip-1")).unwrap();
        let speaker = Speaker::with_program(parent.clone(), fake_player(&dir));
        assert_eq!(speaker.play(&clip(b"one")), json!({ "ok": true }));
        let made: Vec<PathBuf> = made_dirs(&parent).into_iter().filter(|path| *path != planted).collect();
        assert_eq!(made.len(), 1, "{made:?}");
        assert!(played(&dir)[0].starts_with(&format!("{} ", made[0].join("clip-1").display())));
        speaker.shutdown();
        assert!(planted.exists());
        assert_eq!(std::fs::read(&victim).unwrap(), b"keep me");
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn without_a_player_a_clip_or_a_directory_nothing_plays() {
        let dir = scratch("none");
        let speaker = Speaker::with_program(dir.clone(), Arc::new(|| None));
        assert_eq!(speaker.play(&clip(b"one")), json!({ "ok": false, "error": NO_PLAYER }));
        assert!(made_dirs(&dir).is_empty());
        let nowhere: Locate = Arc::new(|| Some((Program::Aplay, PathBuf::from("/nonexistent/aplay"))));
        // Not base64, or nothing in it: no directory made either.
        let speaker = Speaker::with_program(dir.clone(), nowhere.clone());
        assert_eq!(speaker.play("not base64!"), json!({ "ok": false, "error": "the clip cannot be decoded" }));
        assert_eq!(speaker.play(""), json!({ "ok": false, "error": "the clip is empty" }));
        assert!(made_dirs(&dir).is_empty());
        // A player that cannot be started: it says so, and the clip's file is gone.
        let answer = speaker.play(&clip(b"one"));
        assert!(answer["error"].as_str().unwrap().starts_with("aplay: "), "{answer}");
        let made = made_dirs(&dir);
        assert_eq!(std::fs::read_dir(&made[0]).unwrap().count(), 0);
        speaker.shutdown();
        // Nowhere to keep the clip.
        let speaker = Speaker::with_program(dir.join("gone"), nowhere);
        let answer = speaker.play(&clip(b"one"));
        assert!(answer["error"].as_str().unwrap().starts_with("cannot keep the clip"), "{answer}");
        let _ = std::fs::remove_dir_all(&dir);
    }

    /// Plays a quiet half-second tone on the machine's speaker with the player found on PATH and
    /// prints how much longer than the tone that took: `cargo test -- --ignored --nocapture
    /// plays_on_the_speaker`.
    #[test]
    #[ignore = "needs a player and an audio server"]
    fn plays_on_the_speaker() {
        let dir = scratch("live");
        // 24 kHz mono 16-bit, as the agent's speech is.
        let samples: Vec<u8> = (0..12_000u32).flat_map(|i| (((f64::from(i) * 440.0 * std::f64::consts::TAU / 24_000.0).sin() * 1500.0) as i16).to_le_bytes()).collect();
        let mut wav = Vec::new();
        wav.extend_from_slice(b"RIFF");
        wav.extend_from_slice(&(36 + samples.len() as u32).to_le_bytes());
        wav.extend_from_slice(b"WAVEfmt ");
        wav.extend_from_slice(&16u32.to_le_bytes());
        wav.extend_from_slice(&[1, 0, 1, 0, 0xc0, 0x5d, 0, 0, 0x80, 0xbb, 0, 0, 2, 0, 16, 0]);
        wav.extend_from_slice(b"data");
        wav.extend_from_slice(&(samples.len() as u32).to_le_bytes());
        wav.extend_from_slice(&samples);
        let speaker = Arc::new(Speaker::new(dir.clone()));
        for _ in 0..3 {
            let began = Instant::now();
            assert_eq!(speaker.play(&clip(&wav)), json!({ "ok": true }));
            let took = began.elapsed();
            println!("a 500 ms clip took {took:?}");
            assert!(took >= Duration::from_millis(450) && took < Duration::from_millis(900), "{took:?}");
        }
        // Stopped in the middle, it answers at once.
        let (tx, rx) = mpsc::channel();
        let playing = speaker.clone();
        let data = clip(&wav);
        std::thread::spawn(move || tx.send(playing.play(&data)).unwrap());
        std::thread::sleep(Duration::from_millis(150));
        let began = Instant::now();
        speaker.stop();
        assert_eq!(rx.recv_timeout(Duration::from_secs(5)).unwrap(), json!({ "ok": false, "error": STOPPED }));
        assert!(began.elapsed() < Duration::from_millis(100), "{:?}", began.elapsed());
        speaker.shutdown();
        assert_eq!(std::fs::read_dir(&dir).unwrap().count(), 0);
        let _ = std::fs::remove_dir_all(&dir);
    }
}
