using System;
using System.ComponentModel;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Windows.Forms;

namespace YQDesktop
{
    // Retain the native notify-icon popup for keyboard navigation, focus,
    // work-area positioning and dismissal. Only the painting is application-owned.
    internal sealed class TrayMenu : ContextMenuStrip
    {
        private readonly MenuRenderer painter = new MenuRenderer();
        private readonly ToolStripRenderer system = new ToolStripSystemRenderer();

        internal TrayMenu(Font font, Action restore, Action exit)
        {
            Font = font;
            AccessibleName = Program.Name;
            ShowImageMargin = false;
            AutoSize = false;
            Items.Add("显示主窗口", null, delegate { restore(); });
            Items.Add(new ToolStripSeparator());
            Items.Add("退出", null, delegate { exit(); });
            SetTheme(true);
        }

        internal void SetTheme(bool dark)
        {
            painter.Dark = dark;
            bool contrast = SystemInformation.HighContrast;
            Renderer = contrast ? system : painter;
            BackColor = contrast ? SystemColors.Menu : painter.Surface;
            ForeColor = contrast ? SystemColors.MenuText : painter.Ink;
            Invalidate();
        }

        protected override void OnOpening(CancelEventArgs e)
        {
            SetTheme(painter.Dark);
            int gutter = Px(5), width = Math.Max(Px(156), TextRenderer.MeasureText(Items[0].Text, Font).Width + Px(62));
            int height = Math.Max(Px(36), Font.Height+Px(12));
            foreach (ToolStripItem item in Items)
            {
                item.AutoSize = false;
                item.Size = new Size(width, item is ToolStripSeparator ? Px(7) : height);
            }
            Size = new Size(width, height*2 + Px(7) + 2*gutter);
            base.OnOpening(e);
        }

        protected override void OnLayout(LayoutEventArgs e)
        {
            base.OnLayout(e);
            // DropDownMenu normally reserves an asymmetric checkmark margin.
            int gutter = Px(5), y = gutter;
            foreach (ToolStripItem item in Items)
            {
                SetItemLocation(item, new Point(0,y));
                y += item.Height;
            }
        }

        private int Px(int value) { return (value * DeviceDpi + 48) / 96; }

        protected override void OnSizeChanged(EventArgs e)
        {
            base.OnSizeChanged(e);
            if (Width < Px(24) || Height < Px(24)) return;
            using (var path = RoundBox(Width, Height, Px(10)))
                Region = SystemInformation.HighContrast ? null : new Region(path);
        }

        private static GraphicsPath RoundBox(int width, int height, int radius)
        {
            var path = new GraphicsPath();
            int d = radius * 2;
            path.AddArc(0, 0, d, d, 180, 90);
            path.AddArc(width-d, 0, d, d, 270, 90);
            path.AddArc(width-d, height-d, d, d, 0, 90);
            path.AddArc(0, height-d, d, d, 90, 90);
            path.CloseFigure();
            return path;
        }

        private sealed class MenuRenderer : ToolStripRenderer
        {
            internal bool Dark;
            internal Color Surface { get { return Dark ? Color.FromArgb(29,31,38) : Color.White; } }
            internal Color Ink { get { return Dark ? Color.FromArgb(215,216,224) : Color.FromArgb(65,70,86); } }
            private Color Accent { get { return Dark ? Color.FromArgb(255,114,136) : Color.FromArgb(189,38,66); } }

            protected override void OnRenderToolStripBackground(ToolStripRenderEventArgs e)
            {
                e.Graphics.Clear(Surface);
            }

            protected override void OnRenderToolStripBorder(ToolStripRenderEventArgs e)
            {
                var menu = (TrayMenu)e.ToolStrip;
                e.Graphics.SmoothingMode = SmoothingMode.AntiAlias;
                using (var outline = new Pen(Dark ? Color.FromArgb(66,70,83) : Color.FromArgb(121,132,154), menu.Px(1)))
                using (var path = RoundBox(menu.Width-1, menu.Height-1, menu.Px(10)))
                    e.Graphics.DrawPath(outline, path);
            }

            protected override void OnRenderSeparator(ToolStripSeparatorRenderEventArgs e)
            {
                int inset = ((TrayMenu)e.ToolStrip).Px(9), y = e.Item.Height / 2;
                using (var line = new Pen(Dark ? Color.FromArgb(48,51,62) : Color.FromArgb(190,197,210)))
                    e.Graphics.DrawLine(line, inset, y, e.Item.Width-inset, y);
            }

            protected override void OnRenderMenuItemBackground(ToolStripItemRenderEventArgs e)
            {
                if (!e.Item.Selected) return;
                var menu = (TrayMenu)e.ToolStrip;
                int gutter = menu.Px(5);
                e.Graphics.SmoothingMode = SmoothingMode.AntiAlias;
                using (var fill = new SolidBrush(Dark ? Color.FromArgb(57,35,46) : Color.FromArgb(255,235,239)))
                using (var path = RoundBox(e.Item.Width-2*gutter, e.Item.Height-1, menu.Px(6)))
                {
                    var state = e.Graphics.Save();
                    e.Graphics.TranslateTransform(gutter,0);
                    e.Graphics.FillPath(fill, path);
                    if (!Dark)
                    {
                        using (var border = new Pen(Color.FromArgb(191,98,118), menu.Px(1)))
                            e.Graphics.DrawPath(border, path);
                    }
                    e.Graphics.Restore(state);
                }
            }

            protected override void OnRenderItemText(ToolStripItemTextRenderEventArgs e)
            {
                var menu = (TrayMenu)e.ToolStrip;
                var ink = e.Item.Selected ? Accent : Ink;
                var g = e.Graphics;
                var state = g.Save();
                float scale = menu.Px(18) / 24f;
                g.SmoothingMode = SmoothingMode.AntiAlias;
                g.TranslateTransform(menu.Px(17), (e.Item.Height-menu.Px(18))/2f);
                g.ScaleTransform(scale, scale);
                using (var pen = new Pen(ink, 1.8f) { StartCap=LineCap.Round, EndCap=LineCap.Round, LineJoin=LineJoin.Round })
                {
                    if (e.Item == menu.Items[0])
                    {
                        g.DrawRectangle(pen, 3, 4, 18, 13);
                        g.DrawLine(pen, 12, 17, 12, 20);
                        g.DrawLine(pen, 8, 20, 16, 20);
                    }
                    else
                    {
                        g.DrawArc(pen, 3.5f, 3.5f, 17, 17, -50, 280);
                        g.DrawLine(pen, 12, 3, 12, 12);
                    }
                }
                g.Restore(state);
                int start = menu.Px(44);
                TextRenderer.DrawText(g, e.Text, e.TextFont, new Rectangle(start,0,e.Item.Width-start,e.Item.Height),
                    ink, TextFormatFlags.VerticalCenter | TextFormatFlags.SingleLine | TextFormatFlags.NoPadding);
            }
        }
    }
}
