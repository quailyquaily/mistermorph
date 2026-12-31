// FT351 SPIKE PROBE. NOT BUILT, NOT SIGNED, NOT SHIPPED.
//
// A dummy Share Extension for the questions of ../README.md, and nothing more: no build script
// compiles this file, nsh.json names no extension, and the iPhone app does not read what it
// writes. It was written on Linux, where there is no Swift compiler: it has never been compiled.
// Expect to fix it at the first build on macOS. It is not the feature (FT352).
//
// What it does: takes a shared web address or plain text (no files), writes it into the App
// Group's container in the layout Android's store uses (SharedFiles.java: one directory per share,
// `text`, `subject`, then `ready`), and says that it is staged. It sends nothing, opens nothing
// and never says "sent": iOS does not let a share extension bring its app forward, so the user
// goes back to Morph by hand.

import UIKit
import UniformTypeIdentifiers

final class ShareViewController: UIViewController {
    /// PROPOSED, not registered in the Apple account. The same string must be in both targets'
    /// `com.apple.security.application-groups` entitlement and in both provisioning profiles.
    private static let appGroup = "group.com.mistermorph.console"
    /// As SharedFiles.MAX_TEXT_BYTES and MAX_SUBJECT_BYTES: UTF-8 bytes, cut at a whole character.
    private static let maxTextBytes = 64 * 1024
    private static let maxSubjectBytes = 1024

    private let label = UILabel()
    private let done = UIButton(type: .system)
    private var started = false

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .systemBackground
        label.numberOfLines = 0
        label.textAlignment = .center
        label.text = "Staging…"
        done.setTitle("Done", for: .normal)
        done.isHidden = true
        done.addTarget(self, action: #selector(finish), for: .touchUpInside)
        let stack = UIStackView(arrangedSubviews: [label, done])
        stack.axis = .vertical
        stack.spacing = 16
        stack.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.centerYAnchor.constraint(equalTo: view.centerYAnchor),
            stack.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 24),
            stack.trailingAnchor.constraint(equalTo: view.trailingAnchor, constant: -24),
        ])
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        guard !started else { return }
        started = true
        collect { [weak self] text, subject in
            guard let self else { return }
            let staged = Self.stage(text: text, subject: subject)
            // The words are the probe's claim under test (README, Q3): staged, never "sent".
            self.label.text = staged
                ? "Staged in Morph — switch back to Morph to send"
                : "Could not stage this in Morph"
            self.done.isHidden = false
        }
    }

    @objc private func finish() {
        extensionContext?.completeRequest(returningItems: nil, completionHandler: nil)
    }

    /// What was shared, as text: the web address when there is one, else the plain text; the
    /// subject is the item's title. A link is only text here: nothing opens or fetches it.
    private func collect(_ completion: @escaping (_ text: String, _ subject: String) -> Void) {
        let items = (extensionContext?.inputItems as? [NSExtensionItem]) ?? []
        let lock = NSLock()
        let group = DispatchGroup()
        var address = ""
        var words = ""
        var subject = ""
        for item in items {
            // Under the lock: an earlier item's attachment may already be answering on another queue.
            lock.lock()
            if subject.isEmpty, let title = item.attributedTitle?.string { subject = title }
            if words.isEmpty, let content = item.attributedContentText?.string { words = content }
            lock.unlock()
            for provider in item.attachments ?? [] {
                if provider.hasItemConformingToTypeIdentifier(UTType.url.identifier) {
                    group.enter()
                    provider.loadItem(forTypeIdentifier: UTType.url.identifier, options: nil) { value, _ in
                        // A file's address is a file, which this probe leaves out.
                        if let url = value as? URL, !url.isFileURL {
                            lock.lock()
                            if address.isEmpty { address = url.absoluteString }
                            lock.unlock()
                        }
                        group.leave()
                    }
                } else if provider.hasItemConformingToTypeIdentifier(UTType.plainText.identifier) {
                    group.enter()
                    provider.loadItem(forTypeIdentifier: UTType.plainText.identifier, options: nil) { value, _ in
                        if let text = value as? String {
                            lock.lock()
                            if words.isEmpty { words = text }
                            lock.unlock()
                        }
                        group.leave()
                    }
                }
            }
        }
        group.notify(queue: .main) {
            // Open for FT352: Android keeps EXTRA_TEXT as it came. Here a page's address wins over
            // the words beside it when both came and the words do not hold it.
            let text: String
            if address.isEmpty {
                text = words
            } else if words.isEmpty || words.contains(address) {
                text = words.isEmpty ? address : words
            } else {
                text = words + "\n" + address
            }
            completion(text, subject)
        }
    }

    /// Writes one share: `<container>/shared/<id>/text`, `subject`, and `ready` last, so a reader
    /// never sees half of one. `<id>` is twelve hex digits of the time in milliseconds and sixteen
    /// random ones, as SharedFiles.begin makes them: ids sort by when the share came. Answers true
    /// only when `text` or `subject` was kept and `ready` written; with neither, nothing is left.
    private static func stage(text: String, subject: String) -> Bool {
        guard let container = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: appGroup) else {
            // The entitlement is missing or the profile does not grant the group.
            return false
        }
        let now = Int64(Date().timeIntervalSince1970 * 1000)
        var id = String(format: "%012llx", now)
        for _ in 0..<8 { id += String(format: "%02x", UInt8.random(in: 0...255)) }
        let dir = container.appendingPathComponent("shared", isDirectory: true).appendingPathComponent(id, isDirectory: true)
        do {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            let keptText = try keep(text, at: dir.appendingPathComponent("text"), max: maxTextBytes)
            let keptSubject = try keep(subject, at: dir.appendingPathComponent("subject"), max: maxSubjectBytes)
            guard keptText || keptSubject else {
                // Nothing readable came (a failed attachment, no text, no title): an empty share
                // is not staged, so the caller does not say "Staged".
                try? FileManager.default.removeItem(at: dir)
                return false
            }
            try Data(String(now).utf8).write(to: dir.appendingPathComponent("ready"), options: .atomic)
            return true
        } catch {
            try? FileManager.default.removeItem(at: dir)
            return false
        }
    }

    /// Keeps text within its bound; text that is empty or only white space is not kept. Answers
    /// whether a file was written.
    private static func keep(_ value: String, at file: URL, max: Int) throws -> Bool {
        guard !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return false }
        let bytes = Array(value.utf8)
        var end = min(bytes.count, max)
        // Not in the middle of a character: step back over UTF-8 continuation bytes.
        while end > 0, end < bytes.count, bytes[end] & 0xC0 == 0x80 { end -= 1 }
        try Data(bytes[0..<end]).write(to: file, options: .atomic)
        return true
    }
}
