import SwiftUI
import Intents

final class AppDelegate: NSObject, UIApplicationDelegate {
    func application(_ application: UIApplication,
                     didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        // Start the SIP core as early as possible: iOS may launch the app in the
        // background just to deliver a VoIP push for an incoming call.
        SipManager.shared.start()
        MissedCallNotifier.shared.start()
        return true
    }

    /// Siri calls ("call 203 with SipPhone") are resolved inside the app, no Intents extension needed.
    func application(_ application: UIApplication, handlerFor intent: INIntent) -> Any? {
        intent is INStartCallIntent ? CallIntentHandler.shared : nil
    }

    func application(_ application: UIApplication, continue userActivity: NSUserActivity,
                     restorationHandler: @escaping ([UIUserActivityRestoring]?) -> Void) -> Bool {
        // A setup link normally arrives through .onOpenURL below; this covers it reaching the app delegate.
        if userActivity.activityType == NSUserActivityTypeBrowsingWeb, let url = userActivity.webpageURL {
            return SipManager.shared.openSetupLink(url)
        }
        return CallIntentHandler.dial(from: userActivity)
    }
}

@main
struct SipPhoneApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) var appDelegate
    @StateObject private var sip = SipManager.shared
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        WindowGroup {
            ContentView()
                .environmentObject(sip)
                // Siri, a tap on a SipPhone call in the Phone app's Recents, or CarPlay asked for a call.
                .onContinueUserActivity(NSStringFromClass(INStartCallIntent.self)) { activity in
                    _ = CallIntentHandler.dial(from: activity)
                }
                // A setup link from the MikoPBX module: https://www.simplesipphone.app/setup/#... (a universal
                // link) or simplesipphone://setup#... (the website's setup page). See SetupLink.swift.
                .onOpenURL { url in _ = sip.openSetupLink(url) }
                .task { CallIntentHandler.requestSiriAccessIfNeeded() }
                // Opening the app renews the registration (and the PBX's 7 days online while asleep).
                .onChange(of: scenePhase) { phase in
                    if phase == .active { sip.appBecameActive() }
                }
        }
    }
}
