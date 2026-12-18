using System;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Runtime.InteropServices;
using System.Windows.Forms;
using Microsoft.Web.WebView2.WinForms;

namespace YQDesktop
{
    // Only this window is interactive. Its toolbar belongs to the application,
    // outside the site, and the site has no application messaging interface.
    internal sealed class DouyinWindow : Form
    {
        [DllImport("dwmapi.dll")]
        private static extern int DwmSetWindowAttribute(IntPtr handle, int attribute, ref int value, int length);

        internal readonly WebView2 View = new WebView2 { Dock = DockStyle.Fill };
        internal readonly Button UseWork = new ToolbarButton("选中当前作品", Glyph.Check);
        private readonly Button back = new ToolbarButton("后退", Glyph.Back);
        private readonly Button reload = new ToolbarButton("刷新", Glyph.Refresh);
        private readonly Label status = new StatusLabel { Dock = DockStyle.Fill };
        private readonly Timer expire = new Timer { Interval = 180000 };
        private const string ReadyHint = "播放视频后可添加到首页";
        private string selection = "";
        private bool ready;

        private sealed class StatusLabel : Label
        {
            protected override void OnPaint(PaintEventArgs e)
            {
                const string fullHint = "www.douyin.com    " + ReadyHint;
                string label = Text == ReadyHint && TextRenderer.MeasureText(e.Graphics, fullHint, Font).Width <= Width
                    ? fullHint : Text;
                TextRenderer.DrawText(e.Graphics, label, Font, ClientRectangle, ForeColor, TextFormatFlags.SingleLine |
                    TextFormatFlags.VerticalCenter | TextFormatFlags.EndEllipsis | TextFormatFlags.NoPrefix);
            }
        }

        private enum Glyph { Back, Refresh, Check }

        // Keep the native button's keyboard and accessibility behavior. Measure
        // and draw the same single-line label, leaving only the status flexible.
        private sealed class ToolbarButton : Button
        {
            private readonly Glyph glyph;
            private const TextFormatFlags LabelFlags = TextFormatFlags.SingleLine | TextFormatFlags.NoPrefix |
                TextFormatFlags.NoPadding | TextFormatFlags.VerticalCenter | TextFormatFlags.HorizontalCenter;

            internal ToolbarButton(string label, Glyph icon)
            {
                glyph = icon;
                Text = label;
                Enabled = false;
                AutoSize = true;
                AutoSizeMode = AutoSizeMode.GrowAndShrink;
                Anchor = AnchorStyles.None;
                FlatStyle = FlatStyle.Flat;
                FlatAppearance.BorderSize = 0;
                Cursor = Cursors.Hand;
                DoubleBuffered = true;
            }

            private int Px(int value) { return (value * DeviceDpi + 48) / 96; }
            private int SidePadding { get { return Px(glyph == Glyph.Check ? 20 : 14); } }

            public override Size GetPreferredSize(Size proposedSize)
            {
                Size text = TextRenderer.MeasureText(Text, Font, Size.Empty, LabelFlags);
                return new Size(text.Width + Px(24) + 2 * SidePadding, Math.Max(Px(36), text.Height + Px(12)));
            }

            protected override void OnPaint(PaintEventArgs e)
            {
                bool primary = glyph == Glyph.Check;
                bool dark = Parent.BackColor.GetBrightness() < .5f;
                bool hover = Enabled && ClientRectangle.Contains(PointToClient(MousePosition));
                bool pressed = hover && Capture && (MouseButtons & MouseButtons.Left) != 0;
                Color fill = BackColor;
                if (hover) fill = primary ? Color.FromArgb(183, 36, 62) :
                    dark ? Color.FromArgb(48, 51, 62) : Color.FromArgb(230, 232, 238);
                if (pressed) fill = ControlPaint.Dark(fill, .08f);
                Color ink = Enabled ? ForeColor : dark ? Color.FromArgb(157, 163, 179) : Color.FromArgb(102, 109, 125);
                if (!Enabled && primary) fill = dark ? Color.FromArgb(57, 35, 46) : Color.FromArgb(255, 235, 239);

                var g = e.Graphics;
                g.Clear(Parent.BackColor);
                g.SmoothingMode = SmoothingMode.AntiAlias;
                int inset = Px(2), diameter = Height - 2 * inset;
                if (diameter <= 0) return;
                using (var path = new GraphicsPath())
                using (var brush = new SolidBrush(fill))
                {
                    path.AddArc(inset, inset, diameter, diameter, 90, 180);
                    path.AddArc(Width - inset - diameter, inset, diameter, diameter, -90, 180);
                    path.CloseFigure();
                    g.FillPath(brush, path);
                    if (Focused && ShowFocusCues)
                    {
                        using (var ring = new Pen(dark ? Color.FromArgb(255, 135, 156) : Color.FromArgb(205, 37, 70), Px(2)))
                            g.DrawPath(ring, path);
                    }
                }
                DrawGlyph(g, ink);
                TextRenderer.DrawText(g, Text, Font, new Rectangle(Px(24), 0, Width - Px(24), Height), ink, LabelFlags);
            }

            // Match i-back, i-refresh and i-check in the main window's 24-unit icon set.
            private void DrawGlyph(Graphics g, Color ink)
            {
                var state = g.Save();
                float scale = Px(18) / 24f;
                g.TranslateTransform(SidePadding, (Height - Px(18)) / 2f);
                g.ScaleTransform(scale, scale);
                using (var pen = new Pen(ink, 1.9f) { StartCap = LineCap.Round, EndCap = LineCap.Round, LineJoin = LineJoin.Round })
                {
                    if (glyph == Glyph.Back)
                    {
                        g.DrawLine(pen, 4, 12, 20, 12);
                        g.DrawLines(pen, new[] { new Point(11, 5), new Point(4, 12), new Point(11, 19) });
                    }
                    else if (glyph == Glyph.Refresh)
                    {
                        g.DrawArc(pen, 4, 4, 16, 16, 195, 150);
                        g.DrawArc(pen, 4, 4, 16, 16, 15, 150);
                        g.DrawLines(pen, new[] { new Point(3, 3), new Point(3, 9), new Point(9, 9) });
                        g.DrawLines(pen, new[] { new Point(15, 15), new Point(21, 15), new Point(21, 21) });
                    }
                    else g.DrawLines(pen, new[] { new Point(5, 12), new Point(10, 17), new Point(19, 7) });
                }
                g.Restore(state);
            }
        }

        internal DouyinWindow(Form owner, bool dark)
        {
            Text = "抖音网页  ·  " + Program.Name;
            Icon = owner.Icon;
            Font = owner.Font;
            StartPosition = FormStartPosition.CenterParent;
            AutoScaleDimensions = new SizeF(96, 96);
            AutoScaleMode = AutoScaleMode.Dpi;
            var area = Screen.FromControl(owner).WorkingArea;
            int scale = Math.Max(96, owner.DeviceDpi);
            MinimumSize = new Size(Math.Min(area.Width, 610 * scale / 96), 420);
            Size = new Size(Math.Min(area.Width * 9 / 10, 1150 * scale / 96), Math.Min(area.Height * 9 / 10, 810 * scale / 96));
            var bar = new TableLayoutPanel { Dock = DockStyle.Top, AutoSize = true, AutoSizeMode = AutoSizeMode.GrowAndShrink,
                RowCount = 1, ColumnCount = 4, Padding = new Padding(10, 5, 10, 5) };
            bar.RowStyles.Add(new RowStyle(SizeType.AutoSize));
            status.Margin = new Padding(12, 0, 12, 0);
            bar.ColumnStyles.Add(new ColumnStyle(SizeType.AutoSize));
            bar.ColumnStyles.Add(new ColumnStyle(SizeType.AutoSize));
            bar.ColumnStyles.Add(new ColumnStyle(SizeType.Percent, 100));
            bar.ColumnStyles.Add(new ColumnStyle(SizeType.AutoSize));
            bar.Controls.Add(back, 0, 0);
            bar.Controls.Add(reload, 1, 0);
            bar.Controls.Add(status, 2, 0);
            bar.Controls.Add(UseWork, 3, 0);
            Controls.Add(View);
            Controls.Add(bar);
            Status("正在打开抖音网页…");
            back.Click += delegate { if (ready && View.CoreWebView2.CanGoBack) View.CoreWebView2.GoBack(); };
            reload.Click += delegate { if (ready) View.CoreWebView2.Reload(); };
            expire.Tick += delegate { if (!Visible) Close(); };
            FormClosed += delegate { expire.Dispose(); };
            SetTheme(dark);
        }

        internal void SetTheme(bool dark)
        {
            int value = dark ? 1 : 0;
            DwmSetWindowAttribute(Handle, 20, ref value, sizeof(int));
            BackColor = dark ? Color.FromArgb(29, 31, 38) : Color.White;
            View.DefaultBackgroundColor = BackColor;
            ForeColor = dark ? Color.FromArgb(215, 216, 224) : Color.FromArgb(65, 70, 86);
            status.ForeColor = dark ? Color.FromArgb(168, 173, 188) : Color.FromArgb(98, 104, 121);
            reload.BackColor = back.BackColor = dark ? Color.FromArgb(38, 41, 50) : Color.FromArgb(240, 241, 246);
            UseWork.BackColor = Color.FromArgb(200, 47, 76);
            UseWork.ForeColor = Color.White;
        }

        internal void Status(string text) { status.Text = text; }

        internal void Start(string id)
        {
            var core = View.CoreWebView2;
            ready = true;
            core.HistoryChanged += delegate { if (!IsDisposed) back.Enabled = core.CanGoBack; };
            core.NavigationStarting += (sender, args) => {
                if (args.Cancel) return;
                selection = "";
                UseWork.Enabled = false;
                Status("正在加载 www.douyin.com…");
            };
            core.NavigationCompleted += (sender, args) => {
                if (IsDisposed) return;
                UseWork.Enabled = DouyinSession.Allowed(core.Source);
                Status(args.IsSuccess ? ReadyHint : "页面加载失败，请刷新后重试");
            };
            reload.Enabled = true;
            GoToWork(id);
        }

        internal bool Matches(string id)
        {
            if (!ready || View.CoreWebView2 == null) return false;
            if (selection == id) return true;
            Uri url;
            return Uri.TryCreate(View.CoreWebView2.Source, UriKind.Absolute, out url) &&
                url.AbsolutePath.TrimEnd('/') == "/video/" + id;
        }

        internal void GoToWork(string id)
        {
            if (ready) View.CoreWebView2.Navigate("https://www.douyin.com/" + (id.Length == 0 ? "" : "video/" + id));
        }

        internal void SelectWork(string id)
        {
            selection = id;
            Hide();
            expire.Start();
        }

        internal void Reveal()
        {
            expire.Stop();
            if (!Visible) Show();
            if (WindowState == FormWindowState.Minimized) WindowState = FormWindowState.Normal;
            Activate();
        }
    }
}
