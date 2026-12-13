import UIKit
import WebKit

/// A sandbox host, not a general browser. The only bridge is the outer
/// document's loopback connection; never install app script handlers here.
final class MiyaAgentPage: WKWebView, WKNavigationDelegate, WKUIDelegate {
    private let viewID: Int
    private let hostURL: URL?
    private let frameURL: URL?

    init(id: Int, args: [String: Any]) {
        viewID = id
        hostURL = (args["url"] as? String).flatMap { URL(string: $0) }
        frameURL = (args["frame"] as? String).flatMap { URL(string: $0) }
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.allowsInlineMediaPlayback = true
        super.init(frame: .zero, configuration: config)
        navigationDelegate = self
        uiDelegate = self
        allowsLinkPreview = false
        isOpaque = false
        backgroundColor = .clear
        scrollView.contentInsetAdjustmentBehavior = .never
        guard let hostURL, let frameURL, hostURL.scheme == "http", hostURL.host == "127.0.0.1",
              frameURL.scheme == hostURL.scheme, frameURL.host == hostURL.host,
              frameURL.port == hostURL.port else {
            failed(URLError(.badURL))
            return
        }
        load(URLRequest(url: hostURL))
    }

    required init?(coder: NSCoder) { fatalError() }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        guard let target = action.targetFrame, let url = action.request.url,
              action.request.httpMethod == "GET", !action.shouldPerformDownload else {
            decisionHandler(.cancel)
            return
        }
        decisionHandler(url == (target.isMainFrame ? hostURL : frameURL) ? .allow : .cancel)
    }

    @available(iOS 18.4, *)
    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping ([URL]?) -> Void) {
        completionHandler(nil)
    }

    private func failed(_ error: Error) {
        PluginHost.emit("miya", "agentPageFailed", ["id": viewID, "message": error.localizedDescription])
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        failed(error)
    }

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        failed(error)
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        failed(WKError(.webContentProcessTerminated))
    }
}
