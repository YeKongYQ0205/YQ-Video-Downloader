using System;
using System.Diagnostics;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Drawing.Imaging;
using System.IO;
using System.Runtime.InteropServices;
using System.Windows.Forms;
using Microsoft.Win32;

namespace YQDesktop
{
    // Paint the very first frame before the browser and the Go process exist.
    // Only the theme choice is mirrored. User preferences still live in the UI.
    internal sealed class StartupScreen : Control
    {
        private readonly Timer frame = new Timer { Interval = 16 };
        private readonly Bitmap logo = LoadIcon();
        private readonly Stopwatch clock = new Stopwatch();
        private readonly bool animate;
        private string choice;
        private Action reveal, finish;
        private bool contentReady;
        private long deadline, leaving = -1;
        internal bool Dark { get; private set; }
        internal bool HasPreference { get { return choice != null; } }

        [DllImport("user32.dll", EntryPoint = "SystemParametersInfoW")]
        private static extern bool SystemParametersInfo(uint action, uint param, out int enabled, uint flags);

        internal static Color Surface(bool dark)
        {
            return dark ? Color.FromArgb(21, 22, 28) : Color.FromArgb(245, 246, 249);
        }

        private static readonly string ThemeFile = Path.Combine(Program.Profile, ProfilePaths.StartupTheme);

        private static bool KnownTheme(string value)
        {
            return value == "dark" || value == "light" || value == "system";
        }

        private static string SavedTheme()
        {
            try
            {
                var file = new FileInfo(ThemeFile);
                if (file.Exists && file.Length <= 12 && (file.Attributes & FileAttributes.ReparsePoint) == 0)
                {
                    string value = File.ReadAllText(ThemeFile);
                    if (KnownTheme(value)) return value;
                }
            }
            catch (Exception) { }
            return null;
        }

        private static bool SystemDark()
        {
            try
            {
                return object.Equals(Registry.GetValue(
                    @"HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize",
                    "AppsUseLightTheme", 0), 0);
            }
            catch (Exception) { return true; }
        }

        internal StartupScreen()
        {
            int enabled;
            animate = !SystemInformation.HighContrast && SystemInformation.UIEffectsEnabled &&
                (!SystemParametersInfo(0x1042, 0, out enabled, 0) || enabled != 0); // SPI_GETCLIENTAREAANIMATION
            choice = SavedTheme();
            Dark = choice == "system" ? SystemDark() : choice != "light";
            BackColor = Surface(Dark);
            AccessibleName = "YQ视频下载器正在启动";
            TabStop = false;
            DoubleBuffered = true;
            SetStyle(ControlStyles.Opaque | ControlStyles.ResizeRedraw, true);
            frame.Tick += delegate { Advance(); };
        }

        internal void SetTheme(bool dark, string preference)
        {
            if (Dark != dark)
            {
                Dark = dark;
                BackColor = Surface(dark);
                Invalidate();
            }
            Reveal();
            if (choice == preference || !KnownTheme(preference)) return;
            try
            {
                // Do not follow a link or overwrite unrelated content at the preference path.
                var file = new FileInfo(ThemeFile);
                if (file.Exists && SavedTheme() == null) return;
                File.WriteAllText(ThemeFile, preference);
                choice = preference;
            }
            catch (Exception) { /* A read-only profile must not prevent startup. */ }
        }

        internal void Begin(Action showWhenReady)
        {
            reveal = showWhenReady;
            clock.Start();
            frame.Start();
        }

        // Older versions kept the chosen theme only in the main WebView.
        // Start their first visible frame when the UI reports that choice.
        private void Reveal()
        {
            var show = reveal;
            if (show == null) return;
            reveal = null;
            clock.Restart();
            if (finish != null) deadline = 1350;
            show();
        }

        internal void PageReady(Action done)
        {
            finish = done;
            // A slow engine must not hide its own error or reconnect screen.
            deadline = clock.ElapsedMilliseconds + 1350;
            Advance();
        }

        internal void ContentReady()
        {
            contentReady = true;
            Advance();
        }

        private void Advance()
        {
            if (reveal != null)
            {
                if (clock.ElapsedMilliseconds < 2200) return;
                Reveal();
            }
            long t = clock.ElapsedMilliseconds;
            if (finish != null && (contentReady || t >= deadline) && (!animate || t >= 590))
            {
                if (leaving < 0) leaving = t;
                if (!animate || t - leaving >= 100)
                {
                    var done = finish;
                    finish = null;
                    frame.Stop();
                    clock.Stop();
                    done();
                    return;
                }
            }
            if (animate && Visible && (t < 590 || leaving >= 0)) Invalidate();
        }

        protected override void Dispose(bool disposing)
        {
            if (disposing)
            {
                frame.Dispose();
                logo.Dispose();
            }
            base.Dispose(disposing);
        }

        protected override void OnPaint(PaintEventArgs e)
        {
            if (ClientSize.Width < 1 || ClientSize.Height < 1) return;
            float ms = animate ? clock.ElapsedMilliseconds : 600f;
            Render(e.Graphics, ClientSize, Dark, ms, leaving < 0 ? 1f : 1f-Ease((ms-leaving)/100));
        }

        private static float Ease(float x)
        {
            x = 1f - Math.Max(0, Math.Min(1, x));
            return 1f - x*x*x;
        }

        private static Bitmap LoadIcon()
        {
            using (var stream = typeof(StartupScreen).Assembly.GetManifestResourceStream("startup.icon.png"))
            using (var png = new Bitmap(stream))
                return new Bitmap(png);
        }

        // Use the actual transparent brand artwork. Only opacity and the
        // dark theme's small entrance scale change, never the logo colours.
        internal void Render(Graphics g, Size size, bool dark, float ms, float opacity = 1f)
        {
            g.Clear(Surface(dark));
            float progress = Ease(ms / 500);
            float scale = dark ? .9f + .1f * progress : 1f;
            int side = Math.Max(1, (int)Math.Round(Math.Min(logo.Width, Math.Min(size.Width * .106f, size.Height * .134f)) * scale));
            var box = new Rectangle((size.Width-side)/2, (size.Height-side)/2, side, side);
            using (var attributes = new ImageAttributes())
            {
                attributes.SetColorMatrix(new ColorMatrix { Matrix33 = progress * opacity });
                attributes.SetWrapMode(WrapMode.TileFlipXY);
                g.InterpolationMode = InterpolationMode.HighQualityBicubic;
                g.PixelOffsetMode = PixelOffsetMode.Half;
                g.DrawImage(logo,box,0,0,logo.Width,logo.Height,GraphicsUnit.Pixel,attributes);
            }
        }
    }
}
