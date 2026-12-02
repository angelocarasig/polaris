// instruments-window.swift: what instruments-shot.sh asks Quartz.
//
//   windows <app>  prints "<window id>\t<layer>\t<title>\t<W>x<H>" for each window of the app
//   locked         exits 0 when the login session is locked or not on the console, 1 when it is not
//   access         exits 0 when this process may record the screen, 1 when it may not
import CoreGraphics
import Foundation

let args = CommandLine.arguments
guard args.count >= 2 else {
    FileHandle.standardError.write("usage: instruments-window.swift windows <app> | locked | access\n".data(using: .utf8)!)
    exit(2)
}

switch args[1] {
case "windows" where args.count == 3:
    let list = CGWindowListCopyWindowInfo([.optionAll], kCGNullWindowID) as? [[String: Any]] ?? []
    for w in list where (w[kCGWindowOwnerName as String] as? String) == args[2] {
        let id = w[kCGWindowNumber as String] as? Int ?? 0
        let title = w[kCGWindowName as String] as? String ?? ""
        let layer = w[kCGWindowLayer as String] as? Int ?? -1
        let bounds = w[kCGWindowBounds as String] as? [String: Any] ?? [:]
        let width = (bounds["Width"] as? NSNumber)?.intValue ?? 0
        let height = (bounds["Height"] as? NSNumber)?.intValue ?? 0
        print("\(id)\t\(layer)\t\(title)\t\(width)x\(height)")
    }
case "locked":
    let session = CGSessionCopyCurrentDictionary() as? [String: Any] ?? [:]
    let locked = (session["CGSSessionScreenIsLocked"] as? Bool) ?? false
    let onConsole = (session[kCGSessionOnConsoleKey as String] as? Bool) ?? false
    exit(locked || !onConsole ? 0 : 1)
case "access":
    exit(CGPreflightScreenCaptureAccess() ? 0 : 1)
default:
    FileHandle.standardError.write("usage: instruments-window.swift windows <app> | locked | access\n".data(using: .utf8)!)
    exit(2)
}
