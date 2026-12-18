using System;
using System.IO;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading.Tasks;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private int folderRequest;
        [DllImport("user32.dll")] private static extern IntPtr GetForegroundWindow();
        [DllImport("user32.dll")] private static extern bool IsIconic(IntPtr window);
        [DllImport("user32.dll")] private static extern bool ShowWindowAsync(IntPtr window, int cmd);
        [DllImport("user32.dll")] private static extern bool SetWindowPos(IntPtr hwnd, IntPtr after, int x, int y, int width, int height, uint flags);
        [DllImport("user32.dll")] private static extern int GetWindowLongW(IntPtr hwnd, int index);
        [DllImport("user32.dll", CharSet = CharSet.Unicode)]
        private static extern int GetClassName(IntPtr hwnd, StringBuilder name, int size);

        [DllImport("user32.dll")] private static extern IntPtr GetAncestor(IntPtr window, uint flags);
        [DllImport("user32.dll")] private static extern bool IsWindowVisible(IntPtr window);
        [DllImport("user32.dll")] private static extern bool GetLastInputInfo(ref InputInfo info);
        private struct InputInfo { public uint size, tick; }

        private static uint LastInput()
        {
            var info = new InputInfo { size = 8 };
            return GetLastInputInfo(ref info) ? info.tick : 0;
        }

        // Query only the requested directory. A caption cannot identify a
        // folder, and enumerating unrelated Explorer tabs is unnecessary.
        [DllImport("shell32.dll", CharSet = CharSet.Unicode, ExactSpelling = true)]
        private static extern int SHParseDisplayName(string path, IntPtr context, out IntPtr id, uint flags, IntPtr attrs);
        [DllImport("shell32.dll")] private static extern int ILGetSize(IntPtr id);

        [ComImport, Guid("85CB6900-4D95-11CF-960C-0080C7F4EE85"), InterfaceType(ComInterfaceType.InterfaceIsDual)]
        private interface IShellWindows
        {
            // Eight unused slots after IDispatch, up to FindWindowSW in exdisp.h.
            void _VtblGap1_8();
            [PreserveSig] int FindWindowSW([In, MarshalAs(UnmanagedType.Struct)] ref object location,
                [In, MarshalAs(UnmanagedType.Struct)] ref object root, int kind, out int window, int options, out IntPtr dispatch);
        }

        private static byte[] FolderId(string folder)
        {
            IntPtr id;
            if (SHParseDisplayName(folder, IntPtr.Zero, out id, 0, IntPtr.Zero) < 0 || id == IntPtr.Zero) return null;
            try
            {
                var bytes = new byte[ILGetSize(id)];
                Marshal.Copy(id, bytes, 0, bytes.Length);
                return bytes;
            }
            finally { Marshal.FreeCoTaskMem(id); }
        }

        private static IntPtr FindFolder(byte[] id)
        {
            if (id == null) return IntPtr.Zero;
            var clsid = new Guid("9BA05972-F6A8-11CF-A442-00A0C90A8F39");
            var windows = (IShellWindows)Activator.CreateInstance(Type.GetTypeFromCLSID(clsid));
            try
            {
                object location = id, root = null;
                for (int kind = 1; kind >= 0; kind--) // SWC_BROWSER, SWC_EXPLORER
                {
                    int handle;
                    IntPtr dispatch;
                    int hr = windows.FindWindowSW(ref location, ref root, kind, out handle, 0, out dispatch);
                    if (dispatch != IntPtr.Zero) Marshal.Release(dispatch);
                    if (hr != 0 || handle == 0) continue;
                    var tab = new IntPtr(handle);
                    if (!IsWindowVisible(tab)) continue;
                    var window = GetAncestor(tab, 2); // GA_ROOT for a Windows 11 tab.
                    var name = new StringBuilder(64);
                    GetClassName(window, name, name.Capacity);
                    if (name.ToString() == "CabinetWClass" || name.ToString() == "ExploreWClass") return window;
                }
                return IntPtr.Zero;
            }
            finally { Marshal.ReleaseComObject(windows); }
        }

        private const uint NoMove = 2, NoSize = 1, NoActivate = 16, AsyncPos = 0x4000;
        private const uint KeepBounds = NoMove | NoSize;
        private const uint Previous = 3, Next = 2;

        private bool BehindOwner(IntPtr target)
        {
            IntPtr window = Handle;
            for (int n = 0; n < 500 && window != IntPtr.Zero; n++)
            {
                window = GetWindow(window, Next);
                if (window == target) return true;
            }
            return false;
        }

        private async void RevealFolder(string folder)
        {
            if (String.IsNullOrEmpty(folder) || !Path.IsPathRooted(folder)) return;
            int request = ++folderRequest;
            byte[] id;
            try { id = await Task.Run(() => FolderId(folder)); }
            catch (Exception) { return; }
            if (id == null) return;
            uint? shownAt = null;
            int reorders = 0, activations = 0, above = 0, restores = 0;
            for (int i = 0; i < 20; i++)
            {
                await Task.Delay(i < 5 ? 80 : 200);
                if (closing || request != folderRequest || picking || !Visible) return;
                IntPtr target;
                try { target = await Task.Run(() => FindFolder(id)); }
                catch (Exception) { return; } // Explorer may have restarted.
                if (closing || request != folderRequest || picking || !Visible) return;
                if (target == IntPtr.Zero) continue;
                if (shownAt.HasValue && LastInput() != shownAt.Value) return;
                var foreground = GetForegroundWindow();
                // 用户已切换到其他程序时，不再移动或还原任何窗口。
                if (foreground != IntPtr.Zero && foreground != Handle && foreground != target) return;
                if (IsIconic(target))
                {
                    if (shownAt.HasValue || restores++ >= 3) return;
                    ShowWindowAsync(target, foreground == Handle ? 9 : 4); // SW_RESTORE / SW_SHOWNOACTIVATE
                    continue;
                }
                if (foreground == Handle && activations++ < 3)
                {
                    SetWindowPos(target, IntPtr.Zero, 0, 0, 0, 0, KeepBounds | AsyncPos);
                    SetForegroundWindow(target);
                    if (GetForegroundWindow() == target) shownAt = LastInput();
                    continue;
                }
                // Explorer creates tabs and applies saved bounds asynchronously.
                // Verify the actual order after the Shell has handled our request.
                if (!BehindOwner(target))
                {
                    if (++above >= 2) return;
                    if (foreground == target) shownAt = LastInput();
                    continue;
                }
                above = 0;
                if (reorders++ < 2 || foreground == Handle)
                {
                    IntPtr after = GetWindow(Handle, Previous);
                    if (after != IntPtr.Zero && (GetWindowLongW(after, -20) & 8) != 0) after = IntPtr.Zero;
                    SetWindowPos(target, after, 0, 0, 0, 0, KeepBounds | NoActivate | AsyncPos);
                }
                else
                {
                    // A background process can be prevented from raising another
                    // window. Lower only our own window, leaving focus untouched.
                    SetWindowPos(Handle, target, 0, 0, 0, 0, KeepBounds | NoActivate);
                    if (reorders >= 4) return;
                }
            }
        }
    }
}
