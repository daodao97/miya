import Foundation
import ImageIO
import Security
import UIKit
import WebKit
import QuickLook

private func miyaLanguage() -> String {
    let preferred = UserDefaults.standard.stringArray(forKey: "AppleLanguages") ?? Locale.preferredLanguages
    for tag in preferred {
        let language = tag.lowercased().replacingOccurrences(of: "_", with: "-")
        if language.hasPrefix("zh") && !language.contains("hant") && !["zh-tw", "zh-hk", "zh-mo"].contains(language) { return "zh-Hans" }
        if language.hasPrefix("en") { return "en" }
    }
    return "en"
}

private func miyaText(_ key: String) -> String {
    guard let path = Bundle.main.path(forResource: miyaLanguage(), ofType: "lproj"),
          let bundle = Bundle(path: path) else { return key }
    return bundle.localizedString(forKey: key, value: key, table: nil)
}

/// Miya's native code (miyanative): its file and web service viewer.
final class MiyaPlugin: MyGoPlugin {
    init() {
        PluginHost.registerView("miya.agentPage") { id, args in
            MiyaAgentPage(id: id, args: args)
        }
    }

    func call(_ method: String, _ args: [String: Any], _ reply: @escaping PluginReply) {
        let id = (args["id"] as? NSNumber)?.int64Value ?? 0
        switch method {
        case "attachmentThumbnail":
            guard let path = args["path"] as? String, !path.isEmpty else {
                reply(.failure(PluginFailure("Invalid", "Missing attachment path")))
                return
            }
            let pixels = max(1, min(1024, args["pixels"] as? Int ?? 360))
            DispatchQueue.global(qos: .userInitiated).async {
                let url = URL(fileURLWithPath: path)
                let options: [CFString: Any] = [
                    kCGImageSourceCreateThumbnailFromImageAlways: true,
                    kCGImageSourceCreateThumbnailWithTransform: true,
                    kCGImageSourceThumbnailMaxPixelSize: pixels
                ]
                guard let source = CGImageSourceCreateWithURL(url as CFURL, nil),
                      let image = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary),
                      let jpeg = UIImage(cgImage: image).jpegData(compressionQuality: 0.85) else {
                    DispatchQueue.main.async { reply(.failure(PluginFailure("InvalidImage", "Unable to decode attachment"))) }
                    return
                }
                DispatchQueue.main.async { reply(.success(["data": jpeg.base64EncodedString()])) }
            }
        case "openFiles":
            guard let raw = args["url"] as? String, let url = URL(string: raw), ["http", "https"].contains(url.scheme ?? "") else {
                reply(.failure(PluginFailure("Invalid", "Invalid file URL")))
                return
            }
            guard MiyaFiles.sessions.isEmpty else {
                reply(.failure(PluginFailure("Busy", "Another presentation is active")))
                return
            }
            MiyaFiles.open(id, url) { reply(.success(nil)) }
        case "closeFiles":
            MiyaFiles.sessions[id]?.close()
            reply(.success(nil))
        case "icloudRead":
            guard let service = args["service"] as? String, let account = args["account"] as? String else {
                reply(.failure(PluginFailure("Invalid", "Missing service or account")))
                return
            }
            let group = args["accessGroup"] as? String ?? ""
            DispatchQueue.global(qos: .userInitiated).async {
                MiyaICloudKeychain.read(service: service, account: account, accessGroup: group, reply: reply)
            }
        case "icloudWrite":
            guard let service = args["service"] as? String,
                  let account = args["account"] as? String,
                  let encoded = args["data"] as? String,
                  let data = Data(base64Encoded: encoded) else {
                reply(.failure(PluginFailure("Invalid", "Missing keychain arguments")))
                return
            }
            let group = args["accessGroup"] as? String ?? ""
            DispatchQueue.global(qos: .userInitiated).async {
                MiyaICloudKeychain.write(service: service, account: account, accessGroup: group, data: data, reply: reply)
            }
        default:
            reply(.failure(PluginFailure("NoMethod", method)))
        }
    }
}

// It has an isolated web data store and no JavaScript-to-native app bridge.
private final class MiyaFiles: UIViewController, WKNavigationDelegate, WKUIDelegate, WKDownloadDelegate, QLPreviewControllerDataSource, UIAdaptivePresentationControllerDelegate {
    static var sessions: [Int64: MiyaFiles] = [:]
    let id: Int64
    let done: () -> Void
    let initial: URL
    let cache: URL
    var isWebService: Bool { initial.path.hasPrefix("/.miya-web-open/") }
    var isSingleFile: Bool {
        let items = URLComponents(url: initial, resolvingAgainstBaseURL: false)?.queryItems
        return items?.contains(URLQueryItem(name: "single", value: "1")) == true
    }
    var viewerTitle: String {
        if isWebService { return miyaText("Web services") }
        return miyaText(isSingleFile ? "Files" : "Project files")
    }
    var web: WKWebView!
    var downloads: [ObjectIdentifier: (WKDownload, URL?)] = [:]
    var preview: URL?
    var back: UIBarButtonItem!
    var forward: UIBarButtonItem!
    var toggleMode: UIBarButtonItem!
    var save: UIBarButtonItem!
    var finished = false

    init(_ id: Int64, _ url: URL, done: @escaping () -> Void) {
        self.id = id; self.done = done; initial = url
        cache = FileManager.default.temporaryDirectory.appendingPathComponent("miya-files-" + UUID().uuidString, isDirectory: true)
        super.init(nibName: nil, bundle: nil)
    }
    required init?(coder: NSCoder) { fatalError("init(coder:) is unavailable") }
    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .systemBackground
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        web = WKWebView(frame: .zero, configuration: configuration)
        web.navigationDelegate = self; web.uiDelegate = self
        web.allowsBackForwardNavigationGestures = true
        web.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(web)
        NSLayoutConstraint.activate([web.leadingAnchor.constraint(equalTo: view.leadingAnchor), web.trailingAnchor.constraint(equalTo: view.trailingAnchor), web.topAnchor.constraint(equalTo: view.topAnchor), web.bottomAnchor.constraint(equalTo: view.bottomAnchor)])
        navigationItem.title = viewerTitle
        navigationItem.largeTitleDisplayMode = .never
        navigationItem.rightBarButtonItem = UIBarButtonItem(barButtonSystemItem: .done, target: self, action: #selector(close))
        if !isSingleFile {
            navigationItem.leftBarButtonItem = UIBarButtonItem(title: miyaText(isWebService ? "Home" : "Folder"), style: .plain, target: self, action: #selector(home))
        }
        back = UIBarButtonItem(image: UIImage(systemName: "chevron.left"), style: .plain, target: self, action: #selector(goBack))
        back.accessibilityLabel = miyaText("Back")
        forward = UIBarButtonItem(image: UIImage(systemName: "chevron.right"), style: .plain, target: self, action: #selector(goForward))
        forward.accessibilityLabel = miyaText("Forward")
        toggleMode = UIBarButtonItem(image: UIImage(systemName: "chevron.left.forwardslash.chevron.right"), style: .plain, target: self, action: #selector(togglePreviewMode))
        toggleMode.accessibilityLabel = miyaText("Source")
        toggleMode.isEnabled = false
        save = UIBarButtonItem(barButtonSystemItem: .action, target: self, action: #selector(downloadCurrent))
        save.accessibilityLabel = miyaText("Download or share this file")
        if isWebService {
            toolbarItems = [back, .flexibleSpace(), forward, .flexibleSpace(), UIBarButtonItem(barButtonSystemItem: .refresh, target: self, action: #selector(reload))]
        } else {
            toolbarItems = [back, .flexibleSpace(), forward, .flexibleSpace(), UIBarButtonItem(barButtonSystemItem: .refresh, target: self, action: #selector(reload)), .flexibleSpace(), toggleMode, .flexibleSpace(), save]
        }
        navigationController?.setToolbarHidden(false, animated: false)
        var request = URLRequest(url: initial)
        request.setValue(miyaLanguage(), forHTTPHeaderField: "Accept-Language")
        web.load(request)
    }
    @objc func goBack() { web.goBack() }
    @objc func goForward() { web.goForward() }
    @objc func reload() { web.reload() }
    @objc func home() {
        // A file link starts at a document; Folder must still open the project root.
        var destination = URLComponents(url: initial, resolvingAgainstBaseURL: false)
        if !isWebService { destination?.query = nil; destination?.fragment = nil }
        var request = URLRequest(url: destination?.url ?? initial)
        request.setValue(miyaLanguage(), forHTTPHeaderField: "Accept-Language")
        web.load(request)
    }
    func isPreviewableURL(_ url: URL?) -> Bool {
        guard !isWebService, let url, !url.path.hasSuffix("/") else { return false }
        let ext = url.pathExtension.lowercased()
        return ["md", "markdown", "mdx", "html", "htm", "svg", "json"].contains(ext)
    }
    func isSourceView(_ url: URL?) -> Bool {
        guard let url, let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems else { return false }
        return items.contains(where: { $0.name == "miya_view" && $0.value == "source" })
    }
    @objc func togglePreviewMode() {
        guard let url = web.url, isPreviewableURL(url), var parts = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return }
        var items = (parts.queryItems ?? []).filter { $0.name != "miya_view" && $0.name != "raw" && $0.name != "download" }
        if !isSourceView(url) {
            items.append(URLQueryItem(name: "miya_view", value: "source"))
        }
        parts.queryItems = items.isEmpty ? nil : items
        guard let next = parts.url else { return }
        var request = URLRequest(url: next)
        request.setValue(miyaLanguage(), forHTTPHeaderField: "Accept-Language")
        web.load(request)
    }
    @objc func downloadCurrent() {
        guard let url = web.url, var parts = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return }
        parts.queryItems = (parts.queryItems ?? []).filter { $0.name != "download" && $0.name != "miya_view" && $0.name != "raw" } + [URLQueryItem(name: "download", value: "1")]
        if let url = parts.url { web.load(URLRequest(url: url)) }
    }
    func controls() {
        back.isEnabled = web.canGoBack; forward.isEnabled = web.canGoForward
        save.isEnabled = web.url?.path.hasSuffix("/") == false
        let previewable = isPreviewableURL(web.url)
        toggleMode.isEnabled = previewable
        if previewable && isSourceView(web.url) {
            toggleMode.image = UIImage(systemName: "eye")
            toggleMode.accessibilityLabel = miyaText("Preview")
        } else {
            toggleMode.image = UIImage(systemName: "chevron.left.forwardslash.chevron.right")
            toggleMode.accessibilityLabel = miyaText("Source")
        }
        if let title = web.title, !title.isEmpty {
            navigationItem.title = title
        } else if let url = web.url, !url.path.hasSuffix("/"), !url.lastPathComponent.isEmpty {
            navigationItem.title = url.lastPathComponent
        } else {
            navigationItem.title = viewerTitle
        }
    }
    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) { controls() }
    func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) { controls() }
    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        let scheme = action.request.url?.scheme ?? ""
        guard ["http", "https", "about", "blob", "data"].contains(scheme) else { decisionHandler(.cancel); return }
        decisionHandler(action.shouldPerformDownload ? .download : .allow)
    }
    func webView(_ webView: WKWebView, decidePolicyFor response: WKNavigationResponse, decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void) {
        let attachment = (response.response as? HTTPURLResponse)?.value(forHTTPHeaderField: "Content-Disposition")?.lowercased().contains("attachment") == true
        decisionHandler(!response.canShowMIMEType || attachment ? .download : .allow)
    }
    func webView(_ webView: WKWebView, navigationAction: WKNavigationAction, didBecome download: WKDownload) { track(download) }
    func webView(_ webView: WKWebView, navigationResponse: WKNavigationResponse, didBecome download: WKDownload) { track(download) }
    func track(_ download: WKDownload) { downloads[ObjectIdentifier(download)] = (download, nil); download.delegate = self }
    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for action: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
        if action.targetFrame == nil { webView.load(action.request) }; return nil
    }
    func download(_ download: WKDownload, decideDestinationUsing response: URLResponse, suggestedFilename: String, completionHandler: @escaping (URL?) -> Void) {
        let directory = cache.appendingPathComponent(UUID().uuidString, isDirectory: true)
        do {
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
            let name = (suggestedFilename as NSString).lastPathComponent
            let file = directory.appendingPathComponent(name.isEmpty || name == "." || name == ".." ? "download" : name)
            downloads[ObjectIdentifier(download)] = (download, file)
            completionHandler(file)
        } catch { completionHandler(nil); showError(error.localizedDescription) }
    }
    func downloadDidFinish(_ download: WKDownload) {
        guard let (_, file) = downloads.removeValue(forKey: ObjectIdentifier(download)), let file else { return }
        preview = file
        guard presentedViewController == nil else { return }
        if QLPreviewController.canPreview(file as NSURL) {
            let controller = QLPreviewController(); controller.dataSource = self
            present(controller, animated: true)
        } else {
            let controller = UIActivityViewController(activityItems: [file], applicationActivities: nil)
            controller.popoverPresentationController?.barButtonItem = save
            present(controller, animated: true)
        }
    }
    func download(_ download: WKDownload, didFailWithError error: Error, resumeData: Data?) {
        if let (_, file) = downloads.removeValue(forKey: ObjectIdentifier(download)), let file { try? FileManager.default.removeItem(at: file) }
        if !finished { showError(miyaText("Download failed: ") + error.localizedDescription) }
    }
    func numberOfPreviewItems(in controller: QLPreviewController) -> Int { preview == nil ? 0 : 1 }
    func previewController(_ controller: QLPreviewController, previewItemAt index: Int) -> QLPreviewItem { preview! as NSURL }
    func showError(_ message: String) {
        guard presentedViewController == nil else { return }
        let alert = UIAlertController(title: viewerTitle, message: message, preferredStyle: .alert)
        alert.addAction(UIAlertAction(title: miyaText("OK"), style: .default)); present(alert, animated: true)
    }
    @objc func close() { finish(dismiss: true) }
    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) { finish(dismiss: false) }
    func finish(dismiss: Bool) {
        guard !finished else { return }; finished = true
        web?.stopLoading()
        for (download, _) in downloads.values { download.cancel { _ in } }; downloads.removeAll()
        let complete = { [self] in
            Self.sessions.removeValue(forKey: id)
            try? FileManager.default.removeItem(at: cache)
            done()
        }
        if dismiss { navigationController?.dismiss(animated: true, completion: complete) } else { complete() }
    }
    static func open(_ id: Int64, _ url: URL, done: @escaping () -> Void) {
        let viewer = MiyaFiles(id, url, done: done)
        let navigation = UINavigationController(rootViewController: viewer)
        navigation.modalPresentationStyle = .pageSheet
        if let sheet = navigation.sheetPresentationController {
            sheet.detents = [.medium(), .large()]
            sheet.selectedDetentIdentifier = .large
            sheet.prefersGrabberVisible = true
            sheet.prefersScrollingExpandsWhenScrolledToEdge = true
            sheet.prefersEdgeAttachedInCompactHeight = true
        }
        sessions[id] = viewer
        navigation.presentationController?.delegate = viewer
        PluginHost.present(navigation)
    }
}

private enum MiyaICloudKeychain {
    private static func baseQuery(service: String, account: String, accessGroup: String) -> [String: Any] {
        var q: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecAttrSynchronizable as String: true,
            kSecUseDataProtectionKeychain as String: true,
        ]
        if !accessGroup.isEmpty {
            q[kSecAttrAccessGroup as String] = accessGroup
        }
        return q
    }

    static func read(service: String, account: String, accessGroup: String, reply: @escaping PluginReply) {
        var query = baseQuery(service: service, account: account, accessGroup: accessGroup)
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        switch status {
        case errSecSuccess:
            guard let data = result as? Data else {
                reply(.failure(PluginFailure("NotFound", "Empty keychain data")))
                return
            }
            reply(.success(["data": data.base64EncodedString()]))
        case errSecItemNotFound:
            reply(.failure(PluginFailure("NotFound", "Item not found")))
        case errSecMissingEntitlement:
            reply(.failure(PluginFailure("MissingEntitlement", "Keychain access group not entitled")))
        default:
            reply(.failure(PluginFailure("KeychainError", "SecItemCopyMatching failed (\(status))")))
        }
    }

    static func write(service: String, account: String, accessGroup: String, data: Data, reply: @escaping PluginReply) {
        let query = baseQuery(service: service, account: account, accessGroup: accessGroup)
        let update: [String: Any] = [kSecValueData as String: data]
        var status = SecItemUpdate(query as CFDictionary, update as CFDictionary)
        if status == errSecItemNotFound {
            var add = query
            add[kSecValueData as String] = data
            add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
            status = SecItemAdd(add as CFDictionary, nil)
            if status == errSecDuplicateItem {
                status = SecItemUpdate(query as CFDictionary, update as CFDictionary)
            }
        }
        switch status {
        case errSecSuccess:
            reply(.success(nil))
        case errSecMissingEntitlement:
            reply(.failure(PluginFailure("MissingEntitlement", "Keychain access group not entitled")))
        default:
            reply(.failure(PluginFailure("KeychainError", "SecItemWrite failed (\(status))")))
        }
    }
}
