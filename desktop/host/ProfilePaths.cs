using System;
using System.IO;

namespace YQDesktop
{
    // The uninstaller must be able to reset preferences without signing out,
    // and to sign out without resetting preferences.
    internal static class ProfilePaths
    {
        internal const string Main = "WebView2";
        internal const string Bili = "BiliWebView2";
        internal const string Douyin = "DouyinWebView2";
        internal const string Player = "local-player.txt";
        internal const string StartupTheme = "startup-theme.txt";
        internal static string DefaultRoot
        {
            get { return Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
                "DSH-Go", "VideoBatchDesktop"); }
        }
    }
}
