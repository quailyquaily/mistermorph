//! Files the user picked (`morph.file.pick`), their uploads (`morph.file.upload`) and saves
//! (`morph.file.save`). As in the browser, a picked file's bytes stay here: the app holds an id.
use std::{
    collections::{HashMap, HashSet},
    io::{Cursor, Read},
    path::{Path, PathBuf},
    time::{Duration, Instant},
};

use base64::Engine as _;
use serde::Deserialize;
use serde_json::{Value, json};

#[derive(Debug, Clone)]
pub struct Picked {
    pub path: PathBuf,
    pub name: String,
    pub size: u64,
    pub mime: String,
}

impl Picked {
    pub fn describe(path: &Path) -> std::io::Result<Picked> {
        let meta = std::fs::metadata(path)?;
        Ok(Picked {
            path: path.to_path_buf(),
            name: path.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default(),
            size: meta.len(),
            mime: mime_guess::from_path(path).first_raw().unwrap_or("").to_owned(),
        })
    }

    /// The app's `PickedFile`; images get a preview an `Image` can show (see [`Picked::preview`]).
    pub fn to_json(&self, id: &str) -> Value {
        json!({ "id": id, "name": self.name, "size": self.size, "type": self.mime, "preview": self.preview() })
    }

    /// A `data:` URI of the picked image's bytes, or "" for other files, images over
    /// [`PREVIEW_MAX_BYTES`] and files that can no longer be read.
    ///
    /// Not a `file://` URL: nsh checks images, `Image.getSize` and `Image.prefetch` against
    /// `capabilities.network`, which cannot grant a local file (it has no host), and should not:
    /// that would open every file to the app. The bytes the user picked are bytes the app holds,
    /// which nsh shows without a grant, so picking a file lets the app show that file and no other.
    pub fn preview(&self) -> String {
        if !self.mime.starts_with("image/") || self.size > PREVIEW_MAX_BYTES {
            return String::new();
        }
        let mut bytes = Vec::new();
        let read = std::fs::File::open(&self.path).and_then(|f| f.take(PREVIEW_MAX_BYTES + 1).read_to_end(&mut bytes));
        if read.is_err() || bytes.is_empty() || bytes.len() as u64 > PREVIEW_MAX_BYTES {
            return String::new();
        }
        format!("data:{};base64,{}", self.mime, base64::engine::general_purpose::STANDARD.encode(bytes))
    }
}

/// The largest image a picked file's preview carries (the console takes profile images up to 10 MB).
pub const PREVIEW_MAX_BYTES: u64 = 16 << 20;

/// The files the app holds ids of.
#[derive(Default)]
pub struct Registry {
    next: u64,
    files: HashMap<String, Picked>,
    /// The ids of files a paste named (src/paste.rs): looked at again when they are uploaded.
    pasted: HashSet<String>,
}

impl Registry {
    pub fn add(&mut self, picked: Picked) -> String {
        self.next += 1;
        let id = self.next.to_string();
        self.files.insert(id.clone(), picked);
        id
    }

    /// [`Registry::add`] for a file a paste named.
    pub fn add_pasted(&mut self, picked: Picked) -> String {
        let id = self.add(picked);
        self.pasted.insert(id.clone());
        id
    }

    pub fn get(&self, id: &str) -> Option<Picked> {
        self.files.get(id).cloned()
    }

    pub fn is_pasted(&self, id: &str) -> bool {
        self.pasted.contains(id)
    }

    pub fn release(&mut self, id: &str) {
        self.files.remove(id);
        self.pasted.remove(id);
    }
}

/// What `morph.file.pick` answers for the open dialog's choice: nothing when it was cancelled
/// (`None`), else the chosen files `register` gives ids. GPUI's dialog has no type filter: what
/// `accept` refuses, and what cannot be read, is left out and told to `skipped`.
pub fn pick_answer(
    paths: Option<Vec<PathBuf>>,
    accept: &str,
    mut register: impl FnMut(Picked) -> Value,
    mut skipped: impl FnMut(String),
) -> Value {
    let mut list = Vec::new();
    for path in paths.unwrap_or_default() {
        match Picked::describe(&path) {
            Ok(file) if accepts(accept, &file) => list.push(register(file)),
            Ok(file) => skipped(format!("{:?}: not {accept:?}", file.name)),
            Err(err) => skipped(format!("{}: {err}", path.display())),
        }
    }
    Value::Array(list)
}

/// Whether `name` (or its type) is one `accept` (`image/*,.pdf`) lets through; an empty
/// `accept` takes everything.
pub fn accepts(accept: &str, picked: &Picked) -> bool {
    let rules: Vec<String> = accept.split(',').map(|r| r.trim().to_lowercase()).filter(|r| !r.is_empty()).collect();
    if rules.is_empty() {
        return true;
    }
    let name = picked.name.to_lowercase();
    let mime = picked.mime.to_lowercase();
    rules.iter().any(|rule| {
        if rule.starts_with('.') {
            name.ends_with(rule.as_str())
        } else if let Some(prefix) = rule.strip_suffix("/*") {
            mime.starts_with(&format!("{prefix}/"))
        } else {
            &mime == rule
        }
    })
}

/// The local path a dropped `file:` URL names (nsh reports drops as such URLs, percent-encoded:
/// spaces, Unicode); `None` for anything else, a relative path or a URL of another machine. On
/// Windows `file:///C:/a/b` is `C:\a\b` and `file://server/share/a` the UNC path.
pub fn dropped_path(uri: &str) -> Option<PathBuf> {
    let url = url::Url::parse(uri.trim()).ok()?;
    if url.scheme() != "file" {
        return None;
    }
    url.to_file_path().ok().filter(|path| path.is_absolute())
}

/// What a drop from the file manager holds, once all of it was looked at (`morph.file.drop`).
#[derive(Debug)]
pub enum Dropped {
    /// Every entry can be used: the files in the order they were dropped, and at most one
    /// directory (its path as `morph.desktop.pickDirectory` writes one).
    Batch { files: Vec<Picked>, directory: Option<String> },
    /// Nothing of the drop is used. `reason`: `invalid` (not a local path), `unreadable` (gone,
    /// no permission, neither a file nor a directory) or `multiple_directories`; `names`: the
    /// entries it is about.
    Rejected { reason: &'static str, names: Vec<String> },
}

pub fn dropped_name(path: &Path) -> String {
    path.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_else(|| path.display().to_string())
}

/// Looks at every entry of a drop before any of it is used: a batch with one bad entry is refused
/// whole, so a drop never half-applies. Symbolic links count as what they point to. A file must
/// open for reading and a directory must list (macOS answers "no permission" for a protected
/// folder the user did not grant; a file deleted since the drag began is gone); pipes, sockets and
/// devices are not files.
pub fn classify_drop(uris: &[String]) -> Dropped {
    let mut invalid = Vec::new();
    let mut unreadable = Vec::new();
    let mut files = Vec::new();
    let mut directories: Vec<(String, String)> = Vec::new();
    for uri in uris.iter().filter(|uri| !uri.trim().is_empty()) {
        let Some(path) = dropped_path(uri) else {
            invalid.push(uri.trim().to_owned());
            continue;
        };
        let name = dropped_name(&path);
        match std::fs::metadata(&path) {
            Ok(meta) if meta.is_dir() => match (std::fs::read_dir(&path), path.to_str()) {
                (Ok(_), Some(dir)) => directories.push((dir.to_owned(), name)),
                // A path that is not Unicode cannot be told to the agent as text.
                (Ok(_), None) => invalid.push(name),
                (Err(_), _) => unreadable.push(name),
            },
            Ok(meta) if meta.is_file() => match std::fs::File::open(&path).and_then(|_| Picked::describe(&path)) {
                Ok(file) => files.push(file),
                Err(_) => unreadable.push(name),
            },
            _ => unreadable.push(name),
        }
    }
    if !invalid.is_empty() {
        return Dropped::Rejected { reason: "invalid", names: invalid };
    }
    if !unreadable.is_empty() {
        return Dropped::Rejected { reason: "unreadable", names: unreadable };
    }
    if directories.len() > 1 {
        return Dropped::Rejected { reason: "multiple_directories", names: directories.into_iter().map(|(_, name)| name).collect() };
    }
    Dropped::Batch { files, directory: directories.pop().map(|(dir, _)| dir) }
}

/// What `morph.file.drop` answers (`DroppedFiles` in platform.ts): the batch with its files
/// given ids by `register`, or why none of it is used. Nothing is registered for a refused drop.
pub fn drop_answer(dropped: Dropped, mut register: impl FnMut(Picked) -> Value) -> Value {
    match dropped {
        Dropped::Batch { files, directory } => json!({
            "ok": true,
            "files": files.into_iter().map(&mut register).collect::<Vec<_>>(),
            "directory": directory.unwrap_or_default(),
        }),
        Dropped::Rejected { reason, names } => json!({ "ok": false, "reason": reason, "names": names }),
    }
}

#[derive(Debug, Deserialize, Default)]
#[serde(default)]
pub struct UploadRequest {
    pub id: String,
    pub url: String,
    /// The name to send the file under (and its type with it) instead of its own: a pasted JPEG
    /// named `.png` goes as what it is.
    pub name: String,
    pub method: Option<String>,
    pub headers: HashMap<String, String>,
    pub field: String,
    pub fields: HashMap<String, String>,
    /// Send the image cropped, scaled and re-encoded instead of the file (a profile image).
    pub image: Option<ImageTarget>,
}

#[derive(Debug, Deserialize, Clone, Copy, Default, PartialEq)]
#[serde(default)]
pub struct Crop {
    pub sx: f64,
    pub sy: f64,
    pub sw: f64,
    pub sh: f64,
}

#[derive(Debug, Deserialize, Clone, Default)]
#[serde(default)]
pub struct ImageTarget {
    /// The rectangle to keep, in the source image's pixels (after its EXIF orientation, as a
    /// browser draws it).
    pub crop: Crop,
    pub width: u32,
    pub height: u32,
    /// `image/webp` (lossless here: the `image` crate has no lossy WebP encoder), `image/png`
    /// or `image/jpeg`.
    #[serde(rename = "type")]
    pub mime: String,
    /// 0..1, for JPEG.
    pub quality: f64,
}

/// The picked image cropped to `target.crop`, scaled to `target.width`×`target.height` and encoded
/// as `target.mime` (host.js's `encodeImage`).
pub fn encode_image(path: &Path, target: &ImageTarget) -> Result<Vec<u8>, String> {
    use image::{ImageDecoder, ImageReader, imageops::FilterType};
    if target.width == 0 || target.height == 0 {
        return Err("the image size is empty".to_owned());
    }
    let mut decoder = ImageReader::open(path)
        .and_then(|r| r.with_guessed_format())
        .map_err(|e| format!("read the image: {e}"))?
        .into_decoder()
        .map_err(|e| format!("read the image: {e}"))?;
    let orientation = decoder.orientation().unwrap_or(image::metadata::Orientation::NoTransforms);
    let mut source = image::DynamicImage::from_decoder(decoder).map_err(|e| format!("read the image: {e}"))?;
    source.apply_orientation(orientation);
    let (w, h) = (source.width() as f64, source.height() as f64);
    let Crop { sx, sy, sw, sh } = target.crop;
    let x0 = sx.max(0.0).min(w);
    let y0 = sy.max(0.0).min(h);
    let x1 = (sx + sw).max(0.0).min(w);
    let y1 = (sy + sh).max(0.0).min(h);
    if x1 - x0 < 1.0 || y1 - y0 < 1.0 {
        return Err("the crop is outside the image".to_owned());
    }
    let cropped = source.crop_imm(x0.round() as u32, y0.round() as u32, (x1 - x0).round().max(1.0) as u32, (y1 - y0).round().max(1.0) as u32);
    let scaled = cropped.resize_exact(target.width, target.height, FilterType::Lanczos3);
    let mut out = Vec::new();
    match target.mime.as_str() {
        "image/webp" => scaled
            .to_rgba8()
            .write_with_encoder(image::codecs::webp::WebPEncoder::new_lossless(&mut out)),
        "image/png" => scaled.to_rgba8().write_with_encoder(image::codecs::png::PngEncoder::new(&mut out)),
        "image/jpeg" => {
            let quality = if target.quality > 0.0 { (target.quality.min(1.0) * 100.0).round() as u8 } else { 92 };
            scaled
                .to_rgb8()
                .write_with_encoder(image::codecs::jpeg::JpegEncoder::new_with_quality(&mut out, quality.max(1)))
        }
        other => return Err(format!("cannot encode {other}")),
    }
    .map_err(|e| format!("encode the image: {e}"))?;
    Ok(out)
}

/// `.webp` for `image/webp`, `.jpg` for `image/jpeg` (host.js's `extensionOf`).
fn extension_of(mime: &str) -> String {
    let sub = mime.split('/').nth(1).filter(|s| !s.is_empty()).unwrap_or("bin");
    format!(".{}", if sub == "jpeg" { "jpg" } else { sub })
}

fn renamed(name: &str, mime: &str) -> String {
    let stem = match name.rfind('.') {
        Some(dot) => &name[..dot],
        None => name,
    };
    format!("{stem}{}", extension_of(mime))
}

/// Counts what is read and reports it, at most every 50 ms and once at the end.
struct Progress<R, F> {
    inner: R,
    loaded: u64,
    total: u64,
    last: Instant,
    report: F,
}

impl<R: Read, F: FnMut(u64, u64)> Read for Progress<R, F> {
    fn read(&mut self, buf: &mut [u8]) -> std::io::Result<usize> {
        let n = self.inner.read(buf)?;
        self.loaded += n as u64;
        if n == 0 || self.loaded == self.total || self.last.elapsed() >= Duration::from_millis(50) {
            self.last = Instant::now();
            (self.report)(self.loaded, self.total);
        }
        Ok(n)
    }
}

/// `"` and line breaks in a form field's name, as browsers write them.
fn quote(value: &str) -> String {
    value.replace('"', "%22").replace('\r', "%0D").replace('\n', "%0A")
}

/// The multipart body around the file: what comes before it and after it, and its boundary.
pub fn multipart_frame(field: &str, fields: &[(String, String)], picked: &Picked, boundary: &str) -> (Vec<u8>, Vec<u8>) {
    let mut head = String::new();
    for (name, value) in fields {
        head.push_str(&format!("--{boundary}\r\nContent-Disposition: form-data; name=\"{}\"\r\n\r\n{value}\r\n", quote(name)));
    }
    let mime = if picked.mime.is_empty() { "application/octet-stream" } else { &picked.mime };
    head.push_str(&format!(
        "--{boundary}\r\nContent-Disposition: form-data; name=\"{}\"; filename=\"{}\"\r\nContent-Type: {mime}\r\n\r\n",
        quote(field),
        quote(&picked.name)
    ));
    (head.into_bytes(), format!("\r\n--{boundary}--\r\n").into_bytes())
}

fn boundary() -> String {
    use sha2::{Digest, Sha256};
    let seed = format!("{:?}{}{:?}", Instant::now(), std::process::id(), std::thread::current().id());
    let nanos = std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_nanos()).unwrap_or(0);
    let digest = Sha256::digest(format!("{seed}{nanos}"));
    format!("----MisterMorphFormBoundary{}", &hex::encode(digest)[..24])
}

/// Reads a registered file (or re-encodes an image crop) into base64 for JS E2EE transport uploads,
/// so paired `morph.e2e` destinations never enter native HTTP.
pub fn read_for_js(picked: &Picked, name_override: &str, image: Option<&ImageTarget>) -> Result<Value, String> {
    let (sent, bytes) = match image {
        Some(target) => {
            let encoded = encode_image(&picked.path, target)?;
            let sent = Picked {
                path: picked.path.clone(),
                name: renamed(&picked.name, &target.mime),
                size: encoded.len() as u64,
                mime: target.mime.clone(),
            };
            (sent, encoded)
        }
        None => {
            let mut file = crate::paste::open_regular(&picked.path).map_err(|e| format!("the file is gone: {e}"))?;
            let mut buf = Vec::new();
            file.read_to_end(&mut buf).map_err(|e| format!("read file: {e}"))?;
            let mut sent = picked.clone();
            if !name_override.trim().is_empty() {
                sent.name = suggested_name(name_override);
                sent.mime = mime_guess::from_path(&sent.name).first_raw().unwrap_or("").to_owned();
            }
            (sent, buf)
        }
    };
    let mime = if sent.mime.is_empty() { "application/octet-stream" } else { &sent.mime };
    Ok(json!({
        "name": sent.name,
        "type": mime,
        "size": bytes.len(),
        "base64": base64::engine::general_purpose::STANDARD.encode(&bytes),
    }))
}

/// Sends the file to `request.url` (relative URLs go to the backend): multipart under
/// `request.field`, or as the body. The app's `UploadResult`.
pub fn upload(picked: &Picked, request: &UploadRequest, origin: &str, report: impl FnMut(u64, u64) + Send + 'static) -> Result<Value, String> {
    let url = crate::http::resolve(origin, &request.url);
    let method = request.method.clone().filter(|m| !m.trim().is_empty()).unwrap_or_else(|| "POST".to_owned());
    // What is sent: the file, or the image re-encoded.
    let (sent, source): (Picked, Box<dyn Read + Send>) = match &request.image {
        Some(target) => {
            let bytes = encode_image(&picked.path, target)?;
            let sent = Picked { path: picked.path.clone(), name: renamed(&picked.name, &target.mime), size: bytes.len() as u64, mime: target.mime.clone() };
            (sent, Box::new(Cursor::new(bytes)))
        }
        None => {
            let file = crate::paste::open_regular(&picked.path).map_err(|e| format!("the file is gone: {e}"))?;
            let mut sent = picked.clone();
            if !request.name.trim().is_empty() {
                sent.name = suggested_name(&request.name);
                sent.mime = mime_guess::from_path(&sent.name).first_raw().unwrap_or("").to_owned();
            }
            (sent, Box::new(file))
        }
    };
    let has_type = request.headers.keys().any(|k| k.eq_ignore_ascii_case("content-type"));
    let mut builder = ureq::http::Request::builder().method(method.to_uppercase().as_str()).uri(&url);
    for (name, value) in &request.headers {
        builder = builder.header(name, value);
    }
    let (reader, total): (Box<dyn Read + Send>, u64) = if request.field.is_empty() {
        if !has_type && !sent.mime.is_empty() {
            builder = builder.header("Content-Type", &sent.mime);
        }
        (source, sent.size)
    } else {
        let mut fields: Vec<(String, String)> = request.fields.iter().map(|(k, v)| (k.clone(), v.clone())).collect();
        fields.sort();
        let boundary = boundary();
        let (head, tail) = multipart_frame(&request.field, &fields, &sent, &boundary);
        let total = head.len() as u64 + sent.size + tail.len() as u64;
        builder = builder.header("Content-Type", format!("multipart/form-data; boundary={boundary}"));
        (Box::new(Cursor::new(head).chain(source).chain(Cursor::new(tail))), total)
    };
    let body = Progress { inner: reader, loaded: 0, total, last: Instant::now(), report };
    let request = builder
        .body(ureq::SendBody::from_owned_reader(body))
        .map_err(|e| format!("upload failed: {e}"))?;
    let mut response = crate::http::agent_for(&url, None).run(request).map_err(|e| format!("upload failed: {e}"))?;
    let status = response.status();
    let body = response
        .body_mut()
        .with_config()
        .limit(64 << 20)
        .read_to_vec()
        .map_err(|e| format!("upload failed: {e}"))?;
    Ok(json!({
        "ok": status.is_success(),
        "status": status.as_u16(),
        "statusText": status.canonical_reason().unwrap_or(""),
        "body": String::from_utf8_lossy(&body),
    }))
}

#[derive(Debug, Deserialize, Default)]
#[serde(default)]
pub struct SaveRequest {
    pub name: String,
    pub url: Option<String>,
    pub headers: HashMap<String, String>,
    pub text: Option<String>,
    pub base64: Option<String>,
    #[serde(rename = "type")]
    pub mime: Option<String>,
}

/// The bytes to save: the text, the decoded base64, or what the URL answers.
pub fn save_bytes(request: &SaveRequest, origin: &str) -> Result<Vec<u8>, String> {
    if let Some(text) = &request.text {
        return Ok(text.clone().into_bytes());
    }
    if let Some(data) = &request.base64 {
        return base64::engine::general_purpose::STANDARD
            .decode(data.trim())
            .map_err(|e| format!("decode base64: {e}"));
    }
    let Some(url) = request.url.as_deref().filter(|u| !u.trim().is_empty()) else {
        return Err("nothing to save".to_owned());
    };
    let url = crate::http::resolve(origin, url);
    let mut call = crate::http::agent_for(&url, None).get(&url).header("Cache-Control", "no-store");
    for (name, value) in &request.headers {
        call = call.header(name, value);
    }
    let mut response = call.call().map_err(|e| e.to_string())?;
    let status = response.status().as_u16();
    if !(200..300).contains(&status) {
        return Err(format!("HTTP {status}"));
    }
    response.body_mut().with_config().limit(1 << 30).read_to_vec().map_err(|e| e.to_string())
}

/// The name a save dialog suggests.
pub fn suggested_name(name: &str) -> String {
    let name = name.trim().replace(['/', '\\'], "_");
    if name.is_empty() { "download".to_owned() } else { name }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::{
        io::{BufRead, BufReader, Write},
        net::TcpListener,
        sync::{Arc, Mutex},
    };

    fn temp_file(name: &str, bytes: &[u8]) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("morph-files-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let path = dir.join(name);
        std::fs::write(&path, bytes).unwrap();
        path
    }

    fn file_uri(path: &Path) -> String {
        url::Url::from_file_path(path).unwrap().to_string()
    }

    fn drop_dir(name: &str) -> tempfile::TempDir {
        tempfile::Builder::new().prefix(name).tempdir().unwrap()
    }

    #[test]
    fn dropped_urls_become_local_paths() {
        if cfg!(windows) {
            assert_eq!(dropped_path("file:///C:/Users/a%20b/%E6%96%87.txt"), Some(PathBuf::from(r"C:\Users\a b\文.txt")));
            assert_eq!(dropped_path("file://server/share/a.txt"), Some(PathBuf::from(r"\\server\share\a.txt")));
        } else {
            assert_eq!(dropped_path("file:///tmp/a%20b/%E6%96%87%20%F0%9F%93%81.txt"), Some(PathBuf::from("/tmp/a b/文 📁.txt")));
            assert_eq!(dropped_path(" file:///tmp/a%23b%25.txt "), Some(PathBuf::from("/tmp/a#b%.txt")));
            // Another machine's file is not a local path.
            assert_eq!(dropped_path("file://server/share/a.txt"), None);
        }
        for other in ["", "relative.txt", "/tmp/plain-path", "https://example.com/a.txt", "data:text/plain,hi"] {
            assert_eq!(dropped_path(other), None, "{other:?}");
        }
    }

    #[test]
    fn a_drop_is_classified_whole_and_in_order() {
        let root = drop_dir("morph-drop-");
        let first = root.path().join("b 文档.txt");
        let second = root.path().join("a.png");
        let third = root.path().join("c");
        std::fs::write(&first, b"one").unwrap();
        std::fs::write(&second, b"png!").unwrap();
        std::fs::write(&third, b"").unwrap();
        let dir = root.path().join("project 目录");
        std::fs::create_dir(&dir).unwrap();
        let other = root.path().join("other");
        std::fs::create_dir(&other).unwrap();
        let uris = |paths: &[&Path]| paths.iter().map(|p| file_uri(p)).collect::<Vec<_>>();

        // An empty drop is an empty batch.
        assert!(matches!(classify_drop(&[]), Dropped::Batch { files, directory: None } if files.is_empty()));
        assert!(matches!(classify_drop(&["  ".to_owned()]), Dropped::Batch { files, directory: None } if files.is_empty()));

        // Files keep the order of the drop, around the one directory.
        let Dropped::Batch { files, directory } = classify_drop(&uris(&[&first, &dir, &second, &third])) else {
            panic!("the batch was refused");
        };
        assert_eq!(files.iter().map(|f| f.name.as_str()).collect::<Vec<_>>(), ["b 文档.txt", "a.png", "c"]);
        assert_eq!(files.iter().map(|f| f.size).collect::<Vec<_>>(), [3, 4, 0]);
        assert_eq!(directory.as_deref(), dir.to_str());

        // The same file twice is two attachments, as two picks are.
        let Dropped::Batch { files, .. } = classify_drop(&uris(&[&first, &first])) else {
            panic!("the batch was refused");
        };
        assert_eq!(files.len(), 2);

        // Two directories: neither is chosen, and the files are not taken either.
        let Dropped::Rejected { reason, names } = classify_drop(&uris(&[&dir, &first, &other])) else {
            panic!("two directories were taken");
        };
        assert_eq!((reason, names), ("multiple_directories", vec!["project 目录".to_owned(), "other".to_owned()]));

        // A deleted entry refuses the whole drop and is named.
        let gone = root.path().join("gone.txt");
        let Dropped::Rejected { reason, names } = classify_drop(&uris(&[&first, &gone, &dir])) else {
            panic!("a missing file was taken");
        };
        assert_eq!((reason, names), ("unreadable", vec!["gone.txt".to_owned()]));

        // What is not a local file URL is named as it came; it goes before the other reasons.
        let mut mixed = uris(&[&first, &gone]);
        mixed.push("https://example.com/a.txt".to_owned());
        let Dropped::Rejected { reason, names } = classify_drop(&mixed) else {
            panic!("a web address was taken");
        };
        assert_eq!((reason, names), ("invalid", vec!["https://example.com/a.txt".to_owned()]));
    }

    #[cfg(unix)]
    #[test]
    fn a_drop_follows_links_and_refuses_what_cannot_be_read() {
        use std::os::unix::fs::PermissionsExt;
        let root = drop_dir("morph-drop-unix-");
        let file = root.path().join("real.txt");
        std::fs::write(&file, b"text").unwrap();
        let dir = root.path().join("real");
        std::fs::create_dir(&dir).unwrap();
        let file_link = root.path().join("link.txt");
        let dir_link = root.path().join("link");
        let dangling = root.path().join("dangling");
        std::os::unix::fs::symlink(&file, &file_link).unwrap();
        std::os::unix::fs::symlink(&dir, &dir_link).unwrap();
        std::os::unix::fs::symlink(root.path().join("nowhere"), &dangling).unwrap();

        // A link is what it points to, under its own name and path.
        let Dropped::Batch { files, directory } = classify_drop(&[file_uri(&file_link), file_uri(&dir_link)]) else {
            panic!("the links were refused");
        };
        assert_eq!(files.iter().map(|f| (f.name.as_str(), f.size)).collect::<Vec<_>>(), [("link.txt", 4)]);
        assert_eq!(directory.as_deref(), dir_link.to_str());
        assert!(matches!(classify_drop(&[file_uri(&dangling)]), Dropped::Rejected { reason: "unreadable", .. }));

        // A pipe is neither a file nor a directory, and is never opened (that would wait for a writer).
        let pipe = root.path().join("pipe");
        let c_path = std::ffi::CString::new(std::os::unix::ffi::OsStrExt::as_bytes(pipe.as_os_str())).unwrap();
        assert_eq!(unsafe { libc::mkfifo(c_path.as_ptr(), 0o600) }, 0);
        assert!(matches!(classify_drop(&[file_uri(&pipe)]), Dropped::Rejected { reason: "unreadable", .. }));

        // No permission (root reads everything: nothing to check then).
        let secret = root.path().join("secret.txt");
        std::fs::write(&secret, b"x").unwrap();
        std::fs::set_permissions(&secret, std::fs::Permissions::from_mode(0o000)).unwrap();
        let locked = root.path().join("locked");
        std::fs::create_dir(&locked).unwrap();
        std::fs::set_permissions(&locked, std::fs::Permissions::from_mode(0o000)).unwrap();
        if std::fs::File::open(&secret).is_err() {
            let Dropped::Rejected { reason, names } = classify_drop(&[file_uri(&file), file_uri(&secret), file_uri(&locked)]) else {
                panic!("unreadable entries were taken");
            };
            assert_eq!((reason, names), ("unreadable", vec!["secret.txt".to_owned(), "locked".to_owned()]));
        }
        std::fs::set_permissions(&locked, std::fs::Permissions::from_mode(0o700)).unwrap();
    }

    #[test]
    fn a_refused_drop_registers_nothing() {
        let root = drop_dir("morph-drop-answer-");
        let file = root.path().join("notes.txt");
        std::fs::write(&file, b"hello").unwrap();
        let dir = root.path().join("project");
        std::fs::create_dir(&dir).unwrap();
        let registry = std::cell::RefCell::new(Registry::default());
        let mut register = |picked: Picked| {
            let id = registry.borrow_mut().add(picked.clone());
            picked.to_json(&id)
        };
        let refused = drop_answer(classify_drop(&[file_uri(&file), file_uri(&root.path().join("gone"))]), &mut register);
        assert_eq!(refused, json!({ "ok": false, "reason": "unreadable", "names": ["gone"] }));
        let taken = drop_answer(classify_drop(&[file_uri(&file), file_uri(&dir)]), &mut register);
        assert_eq!(taken["ok"], true);
        assert_eq!(taken["directory"], dir.to_str().unwrap());
        assert_eq!(taken["files"], json!([{ "id": "1", "name": "notes.txt", "size": 5, "type": "text/plain", "preview": "" }]));
        assert_eq!(registry.borrow().get("1").unwrap().path, file);
        assert!(registry.borrow().get("2").is_none());
        let files_only = drop_answer(classify_drop(&[file_uri(&file)]), &mut register);
        assert_eq!(files_only["directory"], "");
    }

    #[test]
    fn describes_and_registers_files() {
        let path = temp_file("photo.png", b"png!");
        let picked = Picked::describe(&path).unwrap();
        assert_eq!((picked.name.as_str(), picked.size, picked.mime.as_str()), ("photo.png", 4, "image/png"));
        let mut registry = Registry::default();
        let id = registry.add(picked.clone());
        let json = registry.get(&id).unwrap().to_json(&id);
        assert_eq!(json["type"], "image/png");
        assert_eq!(json["preview"], "data:image/png;base64,cG5nIQ==");
        registry.release(&id);
        assert!(registry.get(&id).is_none());
        let text = Picked::describe(&temp_file("notes.zzz", b"")).unwrap();
        assert_eq!(text.to_json("2")["preview"], "");
        assert_eq!(text.mime, "");
    }

    /// The console's access as nsh enforces it: what `web/console-nsh/nsh.json` declares.
    fn console_access() -> nsh_engine::Access {
        let manifest = concat!(env!("CARGO_MANIFEST_DIR"), "/../../web/console-nsh/nsh.json");
        let manifest: Value = serde_json::from_str(&std::fs::read_to_string(manifest).unwrap()).unwrap();
        let declared = nsh_engine::Capabilities::from_json(&manifest["capabilities"]).unwrap();
        nsh_engine::Access { declared, granted: None }
    }

    #[test]
    fn previews_a_picked_png_the_console_may_load() {
        let path = std::env::temp_dir().join(format!("morph-files-{}/picked-profile-image.png", std::process::id()));
        std::fs::create_dir_all(path.parent().unwrap()).unwrap();
        image::RgbaImage::from_pixel(40, 20, image::Rgba([1, 2, 3, 255])).save(&path).unwrap();
        let picked = Picked::describe(&path).unwrap();
        let preview = picked.preview();
        assert!(preview.starts_with("data:image/png;base64,"), "{preview}");

        // What `Image.getSize`, `Image.prefetch` and `<Image>` check: the picked image is the
        // app's bytes, the same file as a `file://` URL (and any other file) stays refused.
        let access = console_access();
        assert!(access.allows_media(&preview));
        let file_url = url::Url::from_file_path(&path).unwrap().to_string();
        assert!(!access.allows_media(&file_url), "{file_url}");
        let other = url::Url::from_file_path(path.with_file_name("not-picked.png")).unwrap().to_string();
        assert!(!access.allows_media(&other));
        assert!(!access.allows_media("file:///etc/passwd"));

        // The preview is the picked file, with its size.
        let (_, data) = preview.split_once(',').unwrap();
        let bytes = base64::engine::general_purpose::STANDARD.decode(data).unwrap();
        assert_eq!(bytes, std::fs::read(&path).unwrap());
        assert_eq!(image::load_from_memory(&bytes).unwrap().to_rgba8().dimensions(), (40, 20));
    }

    #[test]
    fn previews_only_readable_images_of_bounded_size() {
        let dir = std::env::temp_dir().join(format!("morph-files-{}/previews", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        // Not an image: no preview.
        let text = dir.join("notes.txt");
        std::fs::write(&text, b"hello").unwrap();
        assert_eq!(Picked::describe(&text).unwrap().preview(), "");
        // Larger than the preview carries: none (the console refuses it before it loads).
        let huge = dir.join("huge.png");
        std::fs::File::create(&huge).unwrap().set_len(PREVIEW_MAX_BYTES + 1).unwrap();
        assert_eq!(Picked::describe(&huge).unwrap().preview(), "");
        // Gone since it was picked, or empty: none.
        let gone = Picked { path: dir.join("gone.png"), name: "gone.png".into(), size: 3, mime: "image/png".into() };
        assert_eq!(gone.preview(), "");
        let empty = dir.join("empty.png");
        std::fs::write(&empty, b"").unwrap();
        assert_eq!(Picked::describe(&empty).unwrap().preview(), "");
    }

    #[test]
    fn invalid_images_fail_to_load_not_to_pick() {
        let path = temp_file("broken.png", b"this is not a png");
        let picked = Picked::describe(&path).unwrap();
        // The bytes reach the app, whose `Image.getSize` then fails to decode them: the console's
        // "could not load the image" notice, not a permission error.
        let preview = picked.preview();
        assert!(console_access().allows_media(&preview));
        let (_, data) = preview.split_once(',').unwrap();
        assert!(image::load_from_memory(&base64::engine::general_purpose::STANDARD.decode(data).unwrap()).is_err());
        // Uploading it as a profile image fails with a message, nothing is sent.
        let target = ImageTarget { crop: Crop { sx: 0.0, sy: 0.0, sw: 1.0, sh: 1.0 }, width: 8, height: 8, mime: "image/webp".into(), quality: 0.9 };
        assert!(encode_image(&path, &target).unwrap_err().starts_with("read the image"));
        let request = UploadRequest { url: "http://127.0.0.1:9/profile_image".into(), field: "file".into(), image: Some(target), ..Default::default() };
        assert!(upload(&picked, &request, "", |_, _| {}).unwrap_err().starts_with("read the image"));
    }

    #[test]
    fn answers_picks_and_cancellations() {
        let png = temp_file("pick.png", b"png!");
        let pdf = temp_file("pick.pdf", b"%PDF");
        let mut registry = Registry::default();
        let mut skipped = Vec::new();
        // Cancelled: nothing picked, nothing registered (the profile image stays as it was).
        let cancelled = pick_answer(None, "image/*", |_| panic!("nothing was chosen"), |s| skipped.push(s));
        assert_eq!(cancelled, json!([]));
        // Chosen: what `accept` takes, with ids; the rest is skipped.
        let gone = png.with_file_name("gone.png");
        let answer = pick_answer(
            Some(vec![png.clone(), pdf, gone]),
            "image/png,image/jpeg,image/webp",
            |f| {
                let id = registry.add(f.clone());
                f.to_json(&id)
            },
            |s| skipped.push(s),
        );
        let list = answer.as_array().unwrap();
        assert_eq!(list.len(), 1);
        assert_eq!(list[0]["name"], "pick.png");
        assert!(list[0]["preview"].as_str().unwrap().starts_with("data:image/png;base64,"));
        assert_eq!(registry.get(list[0]["id"].as_str().unwrap()).unwrap().path, png);
        assert_eq!(skipped.len(), 2, "{skipped:?}");
    }

    #[test]
    fn filters_by_accept() {
        let png = Picked { path: "a.png".into(), name: "A.PNG".into(), size: 0, mime: "image/png".into() };
        assert!(accepts("", &png));
        assert!(accepts("image/*", &png));
        assert!(accepts(".pdf, .png", &png));
        assert!(accepts("image/png", &png));
        assert!(!accepts("application/pdf,.pdf", &png));
    }

    #[test]
    fn frames_multipart_bodies() {
        let picked = Picked { path: "x".into(), name: "a\"b.txt".into(), size: 3, mime: String::new() };
        let (head, tail) = multipart_frame("file", &[("topic".into(), "t1".into())], &picked, "BOUND");
        let head = String::from_utf8(head).unwrap();
        assert!(head.starts_with("--BOUND\r\nContent-Disposition: form-data; name=\"topic\"\r\n\r\nt1\r\n"));
        assert!(head.contains("name=\"file\"; filename=\"a%22b.txt\"\r\nContent-Type: application/octet-stream\r\n\r\n"));
        assert_eq!(tail, b"\r\n--BOUND--\r\n");
    }

    /// One HTTP exchange: the request it got (head and de-chunked body), then a 201.
    fn serve_once() -> (String, std::thread::JoinHandle<(String, Vec<u8>)>) {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let origin = format!("http://{}", listener.local_addr().unwrap());
        let handle = std::thread::spawn(move || {
            let (stream, _) = listener.accept().unwrap();
            let mut reader = BufReader::new(stream.try_clone().unwrap());
            let mut head = String::new();
            loop {
                let mut line = String::new();
                reader.read_line(&mut line).unwrap();
                if line == "\r\n" {
                    break;
                }
                head.push_str(&line);
            }
            let mut body = Vec::new();
            let lower = head.to_lowercase();
            if lower.contains("transfer-encoding: chunked") {
                loop {
                    let mut size = String::new();
                    reader.read_line(&mut size).unwrap();
                    let n = usize::from_str_radix(size.trim(), 16).unwrap();
                    let mut chunk = vec![0; n + 2];
                    reader.read_exact(&mut chunk).unwrap();
                    if n == 0 {
                        break;
                    }
                    body.extend_from_slice(&chunk[..n]);
                }
            } else if let Some(len) = lower.lines().find_map(|l| l.strip_prefix("content-length: ")) {
                let mut buf = vec![0; len.trim().parse().unwrap()];
                reader.read_exact(&mut buf).unwrap();
                body = buf;
            }
            let mut stream = stream;
            stream.write_all(b"HTTP/1.1 201 Created\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok").unwrap();
            (head, body)
        });
        (origin, handle)
    }

    #[test]
    fn uploads_multipart_with_progress() {
        let content = vec![b'x'; 200_000];
        let picked = Picked::describe(&temp_file("big.txt", &content)).unwrap();
        let (origin, server) = serve_once();
        let seen = Arc::new(Mutex::new(Vec::new()));
        let sink = seen.clone();
        let request = UploadRequest {
            url: "/api/files".into(),
            field: "file".into(),
            fields: [("topic_id".to_owned(), "t9".to_owned())].into(),
            headers: [("Authorization".to_owned(), "Bearer k".to_owned())].into(),
            ..Default::default()
        };
        let result = upload(&picked, &request, &origin, move |loaded, total| sink.lock().unwrap().push((loaded, total))).unwrap();
        assert_eq!(result["status"], 201);
        assert_eq!(result["ok"], true);
        assert_eq!(result["statusText"], "Created");
        assert_eq!(result["body"], "ok");
        let (head, body) = server.join().unwrap();
        assert!(head.starts_with("POST /api/files HTTP/1.1"), "{head}");
        assert!(head.contains("authorization: Bearer k") || head.contains("Authorization: Bearer k"), "{head}");
        assert!(head.to_lowercase().contains("content-type: multipart/form-data; boundary=----mistermorphformboundary"));
        let text = String::from_utf8_lossy(&body);
        assert!(text.contains("name=\"topic_id\"\r\n\r\nt9\r\n"));
        assert!(text.contains("filename=\"big.txt\"\r\nContent-Type: text/plain\r\n\r\n"));
        let seen = seen.lock().unwrap();
        let (loaded, total) = *seen.last().unwrap();
        assert_eq!(loaded, total);
        assert_eq!(total, body.len() as u64);
    }

    #[test]
    fn uploads_the_exact_bytes_of_a_pasted_file_under_the_name_it_is_given() {
        let content: Vec<u8> = (0..=255u8).cycle().take(70_000).collect();
        let path = temp_file("pasted 文件.png", &content);
        let pasted = crate::paste::resolve(&[path.to_str().unwrap().to_owned()]).unwrap().remove(0).file;
        let picked = crate::paste::recheck(&pasted.path).unwrap();
        let (origin, server) = serve_once();
        let request = UploadRequest { url: format!("{origin}/files/upload"), field: "files".into(), name: "a/photo.jpg".into(), ..Default::default() };
        assert_eq!(upload(&picked, &request, "", |_, _| {}).unwrap()["status"], 201);
        let (_, body) = server.join().unwrap();
        let start = body.windows(4).position(|w| w == b"\r\n\r\n").unwrap() + 4;
        let head = String::from_utf8_lossy(&body[..start]);
        assert!(head.contains("filename=\"a_photo.jpg\"\r\nContent-Type: image/jpeg"), "{head}");
        assert_eq!(&body[start..start + content.len()], &content[..]);
        assert!(body[start + content.len()..].starts_with(b"\r\n--"));
        // Removed since: the upload fails, saying nothing of where it was.
        std::fs::remove_file(&path).unwrap();
        assert_eq!(crate::paste::recheck(&pasted.path).unwrap_err(), crate::paste::UNAVAILABLE);
        let failed = upload(&picked, &request, "", |_, _| {}).unwrap_err();
        assert!(failed.starts_with("the file is gone") && !failed.contains("pasted"), "{failed}");
    }

    #[test]
    fn uploads_a_raw_body() {
        let picked = Picked::describe(&temp_file("raw.json", b"{\"a\":1}")).unwrap();
        let (origin, server) = serve_once();
        let request = UploadRequest { url: format!("{origin}/put"), method: Some("put".into()), ..Default::default() };
        let result = upload(&picked, &request, "http://unused", |_, _| {}).unwrap();
        assert_eq!(result["status"], 201);
        let (head, body) = server.join().unwrap();
        assert!(head.starts_with("PUT /put HTTP/1.1"), "{head}");
        assert!(head.to_lowercase().contains("content-type: application/json"));
        assert_eq!(body, b"{\"a\":1}");
    }

    #[test]
    fn saves_text_base64_and_urls() {
        let text = SaveRequest { text: Some("hi".into()), ..Default::default() };
        assert_eq!(save_bytes(&text, "").unwrap(), b"hi");
        let b64 = SaveRequest { base64: Some("aGk=".into()), ..Default::default() };
        assert_eq!(save_bytes(&b64, "").unwrap(), b"hi");
        assert_eq!(save_bytes(&SaveRequest::default(), "").unwrap_err(), "nothing to save");
        let (origin, server) = serve_once();
        let from_url = SaveRequest { url: Some("/export".into()), headers: [("X-K".to_owned(), "1".to_owned())].into(), ..Default::default() };
        assert_eq!(save_bytes(&from_url, &origin).unwrap(), b"ok");
        let (head, _) = server.join().unwrap();
        assert!(head.starts_with("GET /export HTTP/1.1"));
        assert_eq!(suggested_name(" a/b "), "a_b");
        assert_eq!(suggested_name(""), "download");
    }

    #[test]
    fn crops_scales_and_encodes_images() {
        let path = std::env::temp_dir().join(format!("morph-files-{}/src.png", std::process::id()));
        std::fs::create_dir_all(path.parent().unwrap()).unwrap();
        // 40×20: left half red, right half blue.
        let img = image::RgbaImage::from_fn(40, 20, |x, _| if x < 20 { image::Rgba([255, 0, 0, 255]) } else { image::Rgba([0, 0, 255, 255]) });
        img.save(&path).unwrap();
        let target = ImageTarget { crop: Crop { sx: 20.0, sy: 0.0, sw: 20.0, sh: 20.0 }, width: 8, height: 8, mime: "image/webp".into(), quality: 0.9 };
        let webp = encode_image(&path, &target).unwrap();
        assert_eq!(&webp[..4], b"RIFF");
        assert_eq!(&webp[8..12], b"WEBP");
        let back = image::load_from_memory(&webp).unwrap().to_rgba8();
        assert_eq!(back.dimensions(), (8, 8));
        assert_eq!(back.get_pixel(4, 4).0, [0, 0, 255, 255]);
        let jpeg = encode_image(&path, &ImageTarget { mime: "image/jpeg".into(), ..target.clone() }).unwrap();
        assert_eq!(&jpeg[..2], &[0xFF, 0xD8]);
        assert!(encode_image(&path, &ImageTarget { mime: "image/avif".into(), ..target.clone() }).is_err());
        let outside = ImageTarget { crop: Crop { sx: 50.0, sy: 0.0, sw: 5.0, sh: 5.0 }, ..target.clone() };
        assert!(encode_image(&path, &outside).unwrap_err().contains("outside"));
        assert_eq!(renamed("me.photo.png", "image/webp"), "me.photo.webp");
        assert_eq!(renamed("me", "image/jpeg"), "me.jpg");
    }

    #[test]
    fn uploads_an_encoded_profile_image() {
        let path = std::env::temp_dir().join(format!("morph-files-{}/profile_image.png", std::process::id()));
        std::fs::create_dir_all(path.parent().unwrap()).unwrap();
        image::RgbaImage::from_pixel(30, 30, image::Rgba([10, 200, 10, 255])).save(&path).unwrap();
        let picked = Picked::describe(&path).unwrap();
        let (origin, server) = serve_once();
        let request = UploadRequest {
            url: "/profile_image".into(),
            field: "file".into(),
            image: Some(ImageTarget { crop: Crop { sx: 0.0, sy: 0.0, sw: 30.0, sh: 30.0 }, width: 16, height: 16, mime: "image/webp".into(), quality: 0.9 }),
            ..Default::default()
        };
        let result = upload(&picked, &request, &origin, |_, _| {}).unwrap();
        assert_eq!(result["status"], 201);
        let (_, body) = server.join().unwrap();
        let text = String::from_utf8_lossy(&body);
        assert!(text.contains("filename=\"profile_image.webp\"\r\nContent-Type: image/webp\r\n\r\nRIFF"), "{text}");
    }
}
