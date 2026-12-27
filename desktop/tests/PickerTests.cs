#if UITEST
using System;
using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading.Tasks;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private static class PickerProbe
        {
            [DllImport("user32.dll")] private static extern IntPtr GetWindow(IntPtr hwnd, uint command);
            [DllImport("user32.dll")] internal static extern IntPtr GetForegroundWindow();
            internal static string Focus(IntPtr owner, IntPtr popup, int engineId)
            {
                var fg = GetForegroundWindow();
                if (fg == owner) return "owner";
                if (fg == popup) return "picker";
                uint pid, host;
                if (fg == IntPtr.Zero || GetWindowThreadProcessId(fg, out pid) == 0) return "none";
                GetWindowThreadProcessId(owner, out host);
                return pid == host || pid == engineId ? "app" : "external";
            }
            [DllImport("user32.dll")] internal static extern bool GetWindowRect(IntPtr hwnd, out BoundsRect bounds);
            [DllImport("user32.dll", CharSet = CharSet.Unicode)]
            internal static extern IntPtr FindWindowEx(IntPtr parent, IntPtr after, string type, string title);
            internal struct BoundsRect { public int Left, Top, Right, Bottom; }

            internal static bool Above(IntPtr popup, IntPtr owner)
            {
                for (int i = 0; i < 500 && owner != IntPtr.Zero; i++)
                {
                    owner = GetWindow(owner, 3); // GW_HWNDPREV
                    if (owner == popup) return true;
                }
                return false;
            }

            internal static bool FolderWindow(IntPtr hwnd, string folder)
            {
                var title = new StringBuilder(1024);
                if (!IsWindowVisible(hwnd) || GetWindowText(hwnd, title, title.Capacity) <= 0) return false;
                string text = title.ToString(), name = System.IO.Path.GetFileName(folder);
                return text == folder || text == name || text.StartsWith(name + " - ") || text.StartsWith(folder + " - ");
            }
            [DllImport("user32.dll")] private static extern uint GetWindowThreadProcessId(IntPtr hwnd, out uint process);
            [DllImport("user32.dll")] private static extern bool IsWindowVisible(IntPtr hwnd);
            [DllImport("user32.dll")] internal static extern bool IsWindowEnabled(IntPtr hwnd);
            [DllImport("user32.dll")] internal static extern int GetWindowLongW(IntPtr hwnd, int index);
            [DllImport("user32.dll", CharSet = CharSet.Unicode)] private static extern int GetClassName(IntPtr hwnd, StringBuilder name, int size);
            [DllImport("user32.dll", CharSet = CharSet.Unicode)] private static extern int GetWindowText(IntPtr hwnd, StringBuilder text, int size);
            [DllImport("user32.dll")] internal static extern uint GetDpiForWindow(IntPtr hwnd);
            [DllImport("user32.dll")] internal static extern IntPtr GetWindowDpiAwarenessContext(IntPtr hwnd);
            [DllImport("user32.dll")] internal static extern bool AreDpiAwarenessContextsEqual(IntPtr a, IntPtr b);
            [DllImport("user32.dll")] internal static extern bool PostMessageW(IntPtr hwnd, uint message, IntPtr w, IntPtr l);
            [DllImport("user32.dll")] private static extern IntPtr SendMessageTimeoutW(IntPtr hwnd, uint message, IntPtr w, IntPtr l, uint flags, uint timeout, out IntPtr result);

            // GW_ENABLEDPOPUP may point to a different owned popup even while
            // the same Shell dialog remains in the foreground. Always validate
            // the process, owner, class, title and visibility before using it.
            internal static IntPtr Find(IntPtr owner, int engineId)
            {
                const uint EnabledPopup=6;
                var front=Verified(GetForegroundWindow(),owner,engineId);
                return front!=IntPtr.Zero?front:Verified(GetWindow(owner,EnabledPopup),owner,engineId);
            }
            private static IntPtr Verified(IntPtr hwnd,IntPtr owner,int engineId)
            {
                const uint Owner=4;
                uint pid;
                if (hwnd == IntPtr.Zero || hwnd == owner || GetWindowThreadProcessId(hwnd, out pid) == 0 ||
                    pid != engineId || GetWindow(hwnd, Owner) != owner || !IsWindowVisible(hwnd)) return IntPtr.Zero;
                var name = new StringBuilder(64);
                if (GetClassName(hwnd, name, name.Capacity) == 0 || name.ToString() != "#32770") return IntPtr.Zero;
                return GetWindowText(hwnd, name, name.Capacity) > 0 && name.ToString() == "选择视频保存位置" ? hwnd : IntPtr.Zero;
            }

            internal static IntPtr IconHandle(IntPtr hwnd, int kind)
            {
                const uint GetIcon = 0x7f, AbortIfHung = 2;
                IntPtr icon;
                return SendMessageTimeoutW(hwnd, GetIcon, new IntPtr(kind), IntPtr.Zero, AbortIfHung, 500, out icon) != IntPtr.Zero ?
                    icon : IntPtr.Zero;
            }
        }

        private async Task TestFolderPicker()
        {
            if (phase == "folders")
            {
                Restore();
                await Task.Delay(300);
            }
            bool collapsed = await Script("$('side').hidden") == "true";
            if (collapsed) await ClickUI("#settings");
            await ClickUI("#downloadTab");
            await Wait("folder available", "model.state.status==='idle' && model.state.folder && !$('choose').disabled");
            if (phase == "first" && Environment.GetEnvironmentVariable("YQ_UI_ISOLATE_SHELL")=="1")
            {
                Log("SKIP native shell UI in isolated profile. Checking cancelled engine requests.");
                for (int n=0;n<2;n++)
                {
                    await Script("window.beforePicker=model.home.folder");
                    await ClickUI("#choose");
                    await Wait("isolated folder request returned, same destination", "!model.pending && !$('choose').disabled && model.home.folder===beforePicker && !model.home.warning");
                }
            }
            else
            {
                await CheckFolderPicker();
                await CheckFolderPicker();
            }
            if (phase == "folders") await CheckExplorer("#directory");
            if (collapsed) await ClickUI("#closeSide");
        }

        private async Task BrowseDestination(string suffix)
        {
            await ClickUI("#browseDestination");
            await Wait("browser choice and refreshed space for " + suffix, @"!model.pending && $('destinationDialog').open &&
                $('destinationPath').textContent.endsWith('" + suffix + @"') && $('destinationSpace').textContent.includes('剩余空间') &&
                $('destinationWarning').hidden && !$('rememberFolder').checked && !$('confirmDestination').disabled");
        }

        private async Task TestDownloadDestination()
        {
            if (phase == "destination-restart")
            {
                await Wait("default and recent destinations persisted across restart", @"model.home.custom && model.home.folder.endsWith('新默认位置') &&
                    model.home.recentFolders[0]===model.home.folder && model.home.recentFolders[1].endsWith('本次位置')");
                await Search("/recent.mp4", 1);
                await ClickUI("#all");
                await AskDownloadLocation();
                await ClickUI("#browseDestination");
                await Wait("protected directory rejected without changing current location", @"!model.pending && !$('destinationWarning').hidden &&
                    $('destinationPath').textContent===model.home.folder && model.home.folder.endsWith('新默认位置')");
                await ClickUI("#destinationSelect");
                await Wait("default listed only once, followed by recent locations", @"$('destinationOption0').title===model.home.folder &&
                    $('destinationOption1').title.endsWith('本次位置') && $('destinationList').querySelectorAll('[role=option]').length===model.home.recentFolders.length");
                await ClickUI("#destinationOption1");
                await Wait("recent choice uses original index and refreshes free space", @"$('destinationList').hidden &&
                    $('destinationPath').textContent.endsWith('本次位置') && destinationRequest().recentFolder===2 &&
                    $('destinationSpace').textContent.includes('剩余空间') && $('destinationWarning').hidden && !$('rememberFolder').checked");
                await ClickUI("#rememberFolder");
                await ClickUI("#confirmDestination");
                await Wait("recent choice saves media, moves to front and can become default", @"model.state.status==='done' &&
                    model.state.folder.includes('本次位置') && model.home.folder.endsWith('本次位置') &&
                    model.home.recentFolders[0]===model.home.folder && model.home.recentFolders[1].endsWith('新默认位置') &&
                    model.home.recentFolders.filter(p=>p.endsWith('本次位置')).length===1", 35);
                return;
            }
            await Wait("initial download directory", "model.home.folder.endsWith('初始下载目录') && !batches.size");
            await Script("saveOptions({...preferences(),naming:'',notify:false,theme:'dark'});window.originalRoot=model.home.folder");
            await Search("/destination.mp4", 1);
            await ClickUI("#all");
            await AskDownloadLocation();
            await ClickUI("#destinationSelect");
            await ClickUI("#destinationOption1");
            await Wait("offline folder reports unknown space, not a full disk", @"$('destinationPath').textContent.endsWith('离线目录') &&
                $('destinationSpace').innerText.includes('剩余空间未知') && $('destinationWarning').innerText.includes('重新选择')");
            await ClickUI("#confirmDestination");
            await Wait("offline folder cannot create or redirect a task", @"!model.pending && !batches.size && $('destinationDialog').open &&
                $('destinationPath').textContent.endsWith('离线目录') && !$('destinationWarning').hidden && model.home.folder===originalRoot");
            await ClickUI("#useDefaultFolder");
            await BrowseDestination("本次位置");
            await ClickUI("#rememberFolder");
            await ClickUI("#cancelDestination");
            await Wait("cancel discards both folder and preference", @"model.home.folder===originalRoot && !destination &&
                !model.home.recentFolders?.some(p=>p.endsWith('本次位置')) &&
                model.catalog.selected.has(1) && !batches.size && !$('download').disabled");
            await AskDownloadLocation();
            await BrowseDestination("本次位置");
            await ClickUI("#confirmDestination");
            await Wait("one-off folder used only by first batch", @"batches.size===1 && model.state.status==='done' &&
                model.home.recentFolders[0].endsWith('本次位置') &&
                model.state.folder.includes('本次位置') && model.home.folder===originalRoot && !destination &&
                $('resultsFolder').title.endsWith(originalRoot) && $('openBatch').title===model.state.folder", 35);
            await ClickUI("#again");
            await Search("/destination.mp4", 1);
            await ClickUI("#all");
            await AskDownloadLocation();
            await ClickUI("#destinationSelect");
            await ClickUI("#destinationOption1");
            await Wait("recent location can be selected without browsing", @"$('destinationPath').textContent.endsWith('本次位置') &&
                destinationRequest().recentFolder===1 && model.home.folder===originalRoot");
            await BrowseDestination("新默认位置");
            await ClickUI("#rememberFolder");
            await ClickUI("#confirmDestination");
            await Wait("duplicate confirmation does not change default", @"$('repeatDialog').open && !$('destinationDialog').open &&
                model.home.folder===originalRoot && batches.size===1");
            await Script("lockControls()");
            await Wait("background refresh keeps duplicate confirmation", "$('repeatDialog').open && review?.confirm && destination");
            await ClickUI("#returnToList");
            await Wait("returning from duplicates discards pending location", "!destination && model.home.folder===originalRoot && model.catalog.selected.has(1)");
            await AskDownloadLocation();
            await BrowseDestination("本次位置");
            await ClickUI("#rememberFolder");
            await ClickUI("#confirmDestination");
            await Wait("repeat prompt before skipping", "$('repeatDialog').open");
            await ClickUI("#skipSaved");
            await Wait("skipping all items does not change default", @"!model.pending && !destination && model.home.folder===originalRoot &&
                model.home.recentFolders[0].endsWith('本次位置') && !model.home.recentFolders.some(p=>p.endsWith('新默认位置')) &&
                model.view==='results' && model.catalog.selected.has(1) && batches.size===1");
            await AskDownloadLocation();
            await BrowseDestination("本次位置");
            await BrowseDestination("新默认位置");
            await ClickUI("#rememberFolder");
            await ClickUI("#confirmDestination");
            await Wait("selection retained for re-download", "$('repeatDialog').open && model.home.folder===originalRoot");
            await ClickUI("#downloadAgain");
            await Wait("saved destination only after start", @"batches.size===2 && model.state.status==='done' &&
                model.state.folder.includes('新默认位置') && model.home.folder.endsWith('新默认位置') && model.home.custom &&
                $('resultsFolder').title.endsWith(model.home.folder) && !destination", 35);
            await SelectBatch(1);
            await Wait("new default does not move the earlier batch", @"model.state.folder.includes('本次位置') &&
                $('resultsFolder').title.endsWith('新默认位置') && $('openBatch').title===model.state.folder");
        }

        private async Task TestBatchFolders()
        {
            await Wait("folder shortcut is only in results", "!$('homeFolder') && $('resultsFolder').hidden");
            for (int number = 1; number <= 2; number++)
            {
                if (number > 1) await ClickUI("#again");
                await Search(number == 1 ? "/one.mp4" : "/two.mp4", 1);
                if (number == 2) await CheckExplorer("#resultsFolder");
                await ClickUI("#all");
                if (number == 1)
                {
                    await AskDownloadLocation();
                    await CheckFolderPicker("#browseDestination");
                    await Wait("native picker cancellation leaves destination dialog open", @"$('destinationDialog').open &&
                        $('destinationPath').textContent===model.home.folder && !$('confirmDestination').disabled && !batches.size");
                    await ClickUI("#cancelDestination");
                }
                await DownloadSelection();
                await Wait("folder test batch " + number, "model.state.batch===" + number + " && model.state.status==='done'", 30);
            }
            await SelectBatch(1);
            await CheckExplorer("#openBatch");
            await SelectBatch(2);
            await CheckExplorer("#openBatch");
            await ClickUI("#backHome");
            await Wait("folder shortcut is only in results", "!$('homeFolder') && $('resultsFolder').hidden");
        }

        private async Task CheckExplorer(string selector)
        {
            // Only close a new Explorer window for this run's unique test folder.
            string root = json.Deserialize<string>(await Script("model.home.folder"));
            string folder = selector == "#openBatch" ? json.Deserialize<string>(await Script("model.state.folder")) : root;
            string expected = selector == "#openBatch" ? System.IO.Path.Combine(root, json.Deserialize<string>(await Script("model.state.id"))) : root;
            if (!System.IO.Path.GetFileName(root).StartsWith("YQFolder-UITest-") ||
                System.IO.Path.GetDirectoryName(root) != Program.Profile || expected != folder || System.IO.Path.GetFullPath(folder) != folder)
                throw new Exception("Unexpected Explorer test folder");
            var prior = new System.Collections.Generic.HashSet<IntPtr>();
            IntPtr hwnd = IntPtr.Zero;
            while ((hwnd = PickerProbe.FindWindowEx(IntPtr.Zero, hwnd, "CabinetWClass", null)) != IntPtr.Zero)
                if (IsWindowVisible(hwnd)) prior.Add(hwnd);
            IntPtr prepared = IntPtr.Zero;
            if (selector == "#directory")
            {
                // Prepare a dedicated window for the minimize test, even on
                // machines configured to reuse tabs in an existing window.
                System.IO.Directory.CreateDirectory(folder);
                using (Process.Start(new ProcessStartInfo(folder) { UseShellExecute = true, Verb = "opennewwindow" })) { }
                var id = await Task.Run(() => FolderId(folder));
                for (int i = 0; i < 45 && prepared == IntPtr.Zero; i++)
                {
                    prepared = await Task.Run(() => FindFolder(id));
                    if (prepared == IntPtr.Zero) await Task.Delay(100);
                }
                if (prepared == IntPtr.Zero || prior.Contains(prepared) || !PickerProbe.FolderWindow(prepared, folder))
                    throw new Exception("No dedicated test window. Existing Explorer windows left untouched.");
                try { await CheckMinimizedFolder(prepared, folder); }
                catch
                {
                    if (PickerProbe.FolderWindow(prepared, folder) && FindFolder(id) == prepared)
                        PickerProbe.PostMessageW(prepared, 0x10, IntPtr.Zero, IntPtr.Zero);
                    throw;
                }
            }
            if (phase == "batch-folders")
            {
                // A script click cannot give this window the activation a real
                // mouse click would. Exercise the same wake-up as a second launch.
                Restore();
                await Task.Delay(300);
            }
            IntPtr initial = PickerProbe.GetForegroundWindow();
            bool active = initial == Handle;
            await ClickUI(selector);
            var timer = Stopwatch.StartNew();
            while (timer.ElapsedMilliseconds < 9000)
            {
                await Task.Delay(120);
                hwnd = IntPtr.Zero;
                while ((hwnd = PickerProbe.FindWindowEx(IntPtr.Zero, hwnd, "CabinetWClass", null)) != IntPtr.Zero)
                {
                    if (!PickerProbe.FolderWindow(hwnd, folder)) continue;
                    for (int i=0; i<30 && (!PickerProbe.Above(hwnd, Handle) ||
                        (active && PickerProbe.GetForegroundWindow()!=hwnd)); i++) await Task.Delay(100);
                    bool above = PickerProbe.Above(hwnd, Handle), focused = PickerProbe.GetForegroundWindow() == hwnd;
                    Log("Explorer " + selector + " started active=" + active + ", above owner=" + above + ", foreground=" + focused);
                    try
                    {
                        // RevealFolder must respect an unrelated foreground window.
                        // When Windows declines activation, still require an exact
                        // folder match and verify that the same window kept focus.
                        bool external = phase == "batch-folders" && !active && initial != IntPtr.Zero &&
                            initial != hwnd && PickerProbe.GetForegroundWindow() == initial;
                        if (external) Log("Unchanged external focus during background batch folder request");
                        else if (!above || (active && !focused)) throw new Exception("Explorer was behind the application");
                        IntPtr matched = IntPtr.Zero;
                        var id = await Task.Run(() => FolderId(folder));
                        for (int i = 0; i < 20 && matched == IntPtr.Zero; i++)
                        {
                            matched = await Task.Run(() => FindFolder(id));
                            if (matched == IntPtr.Zero) await Task.Delay(100);
                        }
                        if (matched != hwnd) throw new Exception("Exact Shell folder lookup failed");
                        var other = System.IO.Directory.CreateDirectory(System.IO.Path.Combine(folder, System.IO.Path.GetFileName(folder)));
                        if (await Task.Run(() => FindFolder(FolderId(other.FullName))) != IntPtr.Zero)
                            throw new Exception("Matched an unrelated folder with the same name");
                        Log("OK  exact folder matched, same-name directory ignored, new window=" + !prior.Contains(hwnd));
                        if (selector == "#resultsFolder" && PickerProbe.FolderWindow(hwnd, folder))
                            await CheckCoveredFolder(hwnd, folder);
                    }
                    finally
                    {
                        if (!prior.Contains(hwnd) && PickerProbe.FolderWindow(hwnd, folder))
                            PickerProbe.PostMessageW(hwnd, 0x10, IntPtr.Zero, IntPtr.Zero);
                    }
                    await Task.Delay(450);
                    return;
                }
            }
            throw new Exception("No Explorer window showing the test folder");
        }

        private async Task CheckMinimizedFolder(IntPtr window, string folder)
        {
            ++folderRequest;
            ShowWindowAsync(window, 6); // SW_MINIMIZE, only for our own new test window
            for (int i = 0; i < 15 && !IsIconic(window); i++) await Task.Delay(100);
            if (!IsIconic(window)) throw new Exception("Test Explorer window did not minimize");
            // Simulate a focus change between a Shell reply and the deferred z-order correction.
            using (var other = new System.Windows.Forms.Form { Text = "YQ focus test", ShowInTaskbar = false })
            {
                other.Show(this);
                other.Activate();
                for (int i = 0; i < 20 && PickerProbe.GetForegroundWindow() != other.Handle; i++) await Task.Delay(50);
                if (PickerProbe.GetForegroundWindow() != other.Handle) throw new Exception("Cannot focus temporary window");
                RevealFolder(folder);
                await Task.Delay(750);
                ++folderRequest;
                if (!IsIconic(window) || PickerProbe.GetForegroundWindow() != other.Handle)
                    throw new Exception("Delayed Explorer correction disturbed a different window");
                Log("OK  focus change prevented a delayed restore");
            }
            Activate();
            await ClickUI("#directory");
            for (int i = 0; i < 40 && IsIconic(window); i++) await Task.Delay(100);
            if (IsIconic(window) || !PickerProbe.Above(window, Handle) || !PickerProbe.FolderWindow(window, folder))
                throw new Exception("Existing minimized folder not restored");
            Log("OK  directory click restored minimized Explorer");
        }

        private async Task CheckCoveredFolder(IntPtr window, string folder)
        {
            // Reproduce reuse of a directory already open behind the app.
            // Raise our test form, leaving any existing Explorer tabs alone.
            ++folderRequest;
            if (PickerProbe.GetForegroundWindow() == window) Activate();
            await Task.Delay(160);
            if (!PickerProbe.FolderWindow(window, folder)) throw new Exception("Test directory changed");
            if (PickerProbe.Above(window, Handle))
            {
                IntPtr after = GetWindow(window, Previous);
                if (after != IntPtr.Zero && (GetWindowLongW(after, -20) & 8) != 0) after = IntPtr.Zero;
                SetWindowPos(Handle, after, 0, 0, 0, 0, KeepBounds | NoActivate);
            }
            await Task.Delay(250);
            if (PickerProbe.Above(window, Handle)) throw new Exception("Could not cover test directory");
            bool active = PickerProbe.GetForegroundWindow() == Handle;
            RevealFolder(folder);
            for (int i = 0; i < 45 && !PickerProbe.Above(window, Handle); i++) await Task.Delay(100);
            await Task.Delay(330);
            if (!PickerProbe.FolderWindow(window, folder) || !PickerProbe.Above(window, Handle))
                throw new Exception("Existing Explorer window stayed behind the application");
            Log("OK  restored existing folder from below owner, started active=" + active +
                ", focused=" + (PickerProbe.GetForegroundWindow() == window));
        }

        private async Task CheckFolderPicker(string selector = "#choose")
        {
            string folder = await Script("model.state.folder");
            int engineId = engine.ProcessId;
            bool startedActive = PickerProbe.GetForegroundWindow() == Handle;
            await ClickUI(selector);
            var timer = Stopwatch.StartNew();
            IntPtr dialog;
            while ((dialog = PickerProbe.Find(Handle, engineId)) == IntPtr.Zero)
            {
                if (timer.Elapsed.TotalSeconds > 10) throw new Exception("No owned folder picker from test engine");
                await Task.Delay(70);
            }
            // The Shell sets the caption and icons late in initialization.
            string initial = PickerProbe.Focus(Handle, dialog, engineId);
            await Task.Delay(500);
            if (PickerProbe.Find(Handle, engineId) != dialog) throw new Exception("Folder picker disappeared");
            uint dpi = PickerProbe.GetDpiForWindow(dialog);
            bool perMonitor = PickerProbe.AreDpiAwarenessContextsEqual(PickerProbe.GetWindowDpiAwarenessContext(dialog), new IntPtr(-4));
            bool modal = !PickerProbe.IsWindowEnabled(Handle);
            const int ModalFrame = 1, Topmost = 8, AppWindow = 0x40000;
            IntPtr caption = PickerProbe.IconHandle(Handle, 0), app = PickerProbe.IconHandle(Handle, 1);
            if (caption == IntPtr.Zero) caption = app;
            if (app == IntPtr.Zero) app = caption;
            // The modal thread applies the two icons and frame on a timer.
            // Wait for the same owned dialog to finish initializing under load.
            bool small, large, frame;
            var frameTimer = Stopwatch.StartNew();
            while (true)
            {
                small = caption != IntPtr.Zero && PickerProbe.IconHandle(dialog, 0) == caption;
                large = app != IntPtr.Zero && PickerProbe.IconHandle(dialog, 1) == app;
                frame = (PickerProbe.GetWindowLongW(dialog, -20) & (ModalFrame | Topmost | AppWindow)) == 0;
                if ((small && large && frame) || frameTimer.Elapsed.TotalSeconds >= 2) break;
                await Task.Delay(80);
                if (PickerProbe.Find(Handle, engineId) != dialog) throw new Exception("Folder picker changed during initialization");
            }
            Log("Folder picker DPI=" + dpi + ", PerMonitorV2=" + perMonitor + ", modal=" + modal +
                ", caption icon=" + small + ", large icon=" + large + ", caption frame=" + frame);
            PickerProbe.BoundsRect host, popup;
            PickerProbe.GetWindowRect(Handle, out host);
            PickerProbe.GetWindowRect(dialog, out popup);
            int dx = (popup.Left + popup.Right - host.Left - host.Right) / 2;
            int dy = (popup.Top + popup.Bottom - host.Top - host.Bottom) / 2;
            bool above = PickerProbe.Above(dialog, Handle);
            string focused = PickerProbe.Focus(Handle, dialog, engineId);
            Log("Picker started active=" + startedActive + ", above owner=" + above +
                ", focus transition=" + initial + " to " + focused +
                ", center offset=(" + dx + "," + dy + ")");
            WakeUp();
            await Task.Delay(220);
            bool stayedAbove = PickerProbe.Above(dialog, Handle);
            string restored = PickerProbe.Focus(Handle, dialog, engineId);
            Log("Picker after restore: above owner=" + stayedAbove + ", focus=" + restored);
            const uint CloseDialog = 0x10;
            if (engine == null || engine.ProcessId != engineId || PickerProbe.Find(Handle, engineId) != dialog ||
                !PickerProbe.PostMessageW(dialog, CloseDialog, IntPtr.Zero, IntPtr.Zero))
                throw new Exception("Could not cancel test picker");
            await Wait("folder unchanged after cancellation", "!model.pending && model.state.status==='idle' && " +
                "!model.state.warning && model.state.folder===" + folder + " && !$('choose').disabled");
            // Always require the Z order. If another program was activated
            // after our picker had focus, it must be allowed to keep it.
            bool acquired = initial == "picker" || focused == "picker";
            bool lost = (focused != "picker" && focused != "external") ||
                (restored != "picker" && restored != "external");
            if (!above || !stayedAbove || (startedActive && (!acquired || lost)))
                throw new Exception("Folder picker lost focus or was below the main window");
            var area = System.Windows.Forms.Screen.FromHandle(Handle).WorkingArea;
            if (popup.Left - dx >= area.Left && popup.Top - dy >= area.Top &&
                popup.Right - dx <= area.Right && popup.Bottom - dy <= area.Bottom &&
                (Math.Abs(dx) > 3 || Math.Abs(dy) > 3))
                throw new Exception("Folder picker was not centered over the owning window");
            if (!modal || !PickerProbe.IsWindowEnabled(Handle) || dpi == 0 || !perMonitor || !small || !large || !frame)
                throw new Exception("Folder picker ownership, DPI or icon mismatch");
            Log("OK  owned high-DPI picker with caption and large icons");
        }
    }
}
#endif
