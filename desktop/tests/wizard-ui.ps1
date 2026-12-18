# Exercise only the child of the freshly compiled per-test Inno loader.
# No global keystrokes, desktop clicks or interaction with other installations.
param([switch]$CheckLocation)

if ($testId -notmatch '^YQTest[a-f0-9]{32}$' -or [IO.Path]::GetFileName($testRoot) -ne $testId -or
    $install -ne "$testRoot\Program" -or $moveTarget -ne "$testRoot\迁移 测试\YQ" -or
    [IO.Path]::GetDirectoryName($installer) -ne $testRoot -or
    [IO.Path]::GetFileName($installer) -ne "YQVideoDownloader-Setup-$($product.Version)-x64.exe") {
    throw 'Expected a private installer fixture.'
}

if (!('YQTest.Wizard' -as [type])) {
    Add-Type -TypeDefinition @'
using System;
using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;

namespace YQTest {
    public sealed class Wizard {
        private delegate bool Visit(IntPtr window, IntPtr arg);
        [DllImport("user32.dll")] private static extern bool EnumWindows(Visit callback, IntPtr arg);
        [DllImport("user32.dll")] private static extern bool EnumChildWindows(IntPtr parent, Visit callback, IntPtr arg);
        [DllImport("user32.dll")] private static extern int GetWindowThreadProcessId(IntPtr hwnd, out int process);
        [DllImport("user32.dll")] private static extern bool IsWindowVisible(IntPtr hwnd);
        [DllImport("user32.dll")] private static extern bool IsWindowEnabled(IntPtr hwnd);
        [DllImport("user32.dll")] private static extern bool PostMessageW(IntPtr hwnd, int msg, IntPtr w, IntPtr l);
        [DllImport("user32.dll",CharSet=CharSet.Unicode)] private static extern int GetClassName(IntPtr hwnd, StringBuilder text, int size);
        [DllImport("user32.dll",CharSet=CharSet.Unicode)] private static extern IntPtr SendMessageTimeout(
            IntPtr hwnd,int msg,IntPtr w,StringBuilder text,int flags,int ms,out IntPtr result);
        [DllImport("user32.dll",EntryPoint="SendMessageTimeoutW")] private static extern IntPtr SendTreeMessage(
            IntPtr hwnd,int msg,IntPtr w,IntPtr l,int flags,int ms,out IntPtr result);
        [DllImport("user32.dll")] private static extern IntPtr GetAncestor(IntPtr hwnd, int flags);
        [DllImport("user32.dll")] private static extern bool GetClientRect(IntPtr hwnd, out Rect rect);
        public struct Rect {
            public int Left, Top, Right, Bottom;
            public int Width { get { return Right-Left; } }
            public int Height { get { return Bottom-Top; } }
        }
        private readonly int process;
        public Wizard(int child) { process=child; }

        private bool Available(IntPtr window) {
            int owner;
            return GetWindowThreadProcessId(window,out owner)!=0 && owner==process &&
                IsWindowVisible(window) && IsWindowEnabled(window);
        }
        private IntPtr Find(string name) {
            var watch=Stopwatch.StartNew();
            IntPtr found=IntPtr.Zero;
            while (watch.Elapsed.TotalSeconds < 65) {
                EnumWindows((parent,arg)=>{
                    if (!Available(parent)) return true;
                    EnumChildWindows(parent,(child,unused)=>{
                        if (!Available(child)) return true;
                        var label=new StringBuilder(100);
                        GetClassName(child,label,100);
                        if (label.ToString()!=name) {
                            if (!label.ToString().EndsWith("Button",StringComparison.Ordinal)) return true;
                            IntPtr result;
                            if (SendMessageTimeout(child,13,(IntPtr)100,label,2,500,out result)==IntPtr.Zero ||
                                label.ToString()!=name) return true;
                        }
                        found=child;
                        return false;
                    },IntPtr.Zero);
                    return found==IntPtr.Zero;
                },IntPtr.Zero);
                if (found!=IntPtr.Zero && Available(found)) return found;
                Thread.Sleep(80);
            }
            throw new TimeoutException("Missing installer control: "+name);
        }
        public void Click(string label) {
            if (!PostMessageW(Find(label),245,IntPtr.Zero,IntPtr.Zero)) throw new Exception("Cannot click "+label);
        }
        public void SetFolder(string path) {
            IntPtr result;
            if (SendMessageTimeout(Find("TNewPathEdit"),12,IntPtr.Zero,new StringBuilder(path),2,1000,out result)==IntPtr.Zero ||
                result==IntPtr.Zero) throw new Exception("Cannot enter the installation directory");
        }
        public string Folder() {
            var text=new StringBuilder(1024);
            IntPtr result;
            if (SendMessageTimeout(Find("TNewPathEdit"),13,(IntPtr)text.Capacity,text,2,1000,out result)==IntPtr.Zero)
                throw new Exception("Cannot read the installation directory");
            return text.ToString();
        }
        public Rect Dialog(string control) {
            Rect r;
            if (!GetClientRect(GetAncestor(Find(control),2),out r)) throw new Exception("Missing dialog");
            return r;
        }
        private static IntPtr TreeMessage(IntPtr tree,int message,int relation,IntPtr item) {
            IntPtr result;
            if (SendTreeMessage(tree,message,(IntPtr)relation,item,2,3000,out result)==IntPtr.Zero)
                throw new TimeoutException("Folder tree is not responding");
            return result;
        }
        const int GetNextItem=0x110A, SelectItem=0x110B, Caret=9, Parent=3;
        public bool DriveSelected() {
            var tree=Find("TFolderTreeView");
            var item=TreeMessage(tree,GetNextItem,Caret,IntPtr.Zero);
            return item!=IntPtr.Zero && TreeMessage(tree,GetNextItem,Parent,item)==IntPtr.Zero;
        }
        public void SelectDrive() {
            // Start one level below a drive so this exercises an actual selection change.
            var tree=Find("TFolderTreeView");
            var item=TreeMessage(tree,GetNextItem,Caret,IntPtr.Zero);
            var drive=TreeMessage(tree,GetNextItem,Parent,item);
            if (drive==IntPtr.Zero || TreeMessage(tree,SelectItem,Caret,drive)==IntPtr.Zero)
                throw new Exception("Cannot select the drive root");
        }
    }
}
'@
}

$logName=if ($CheckLocation) {'first-run-ui.log'} else {'location-ui.log'}
$argsForSetup=@('/NORESTART',('/LOG="'+$testRoot+'\'+$logName+'"'))
$loader=Start-Process -FilePath $installer -ArgumentList $argsForSetup -WorkingDirectory $testRoot -WindowStyle Hidden -PassThru
$clock=[Diagnostics.Stopwatch]::StartNew()
do {
    Start-Sleep -Milliseconds 150
    $child=Get-CimInstance -ClassName Win32_Process -Filter "ParentProcessId=$($loader.Id)" |
        Where-Object { $_.Name -eq ([IO.Path]::GetFileNameWithoutExtension($installer)+'.tmp') } |
        Select-Object -First 1
} until ($child -or $loader.HasExited -or $clock.Elapsed.TotalSeconds -gt 20)
if (!$child) { throw 'No isolated setup process.' }
$wizard=[YQTest.Wizard]::new($child.ProcessId)
if ($CheckLocation) {
    function Invoke-YQFolderChoice([string]$Path, [switch]$Cancel) {
        $wizard.Click('更改')
        $null=$wizard.Dialog('TFolderTreeView')
        $wizard.SetFolder($Path)
        if ($Cancel) { $wizard.Click('取消') } else { $wizard.Click('确定') }
        $null=$wizard.Dialog('更改')
        return $wizard.Folder()
    }
    $main=$wizard.Dialog('更改')
    $initial=$wizard.Folder()
    # A virtual child avoids enumerating the contents of the user's TEMP folder.
    $drive=[IO.Path]::GetPathRoot($testRoot)
    $wizard.SetFolder($drive+$testId)
    $wizard.Click('更改')
    $picker=$wizard.Dialog('TFolderTreeView')
    $virtual=$wizard.Folder()
    $wizard.SelectDrive()
    $preview=$wizard.Folder()
    $wizard.Click('确定')
    $null=$wizard.Dialog('更改')
    $confirmed=$wizard.Folder()
    $wizard.Click('更改')
    $atDrive=$wizard.DriveSelected()
    $wizard.Click('确定')
    $null=$wizard.Dialog('更改')
    $repeat=$wizard.Folder()
    $typed=Invoke-YQFolderChoice 'E:\'
    $custom=Invoke-YQFolderChoice 'E:\自定义 位置\下载器'
    $cancelled=Invoke-YQFolderChoice 'D:\' -Cancel
    $wizard.Click('取消')
    $wizard.Click('是(&Y)')
    if (!$loader.WaitForExit(15000) -or $loader.ExitCode -ne 2 -or (Test-Path -LiteralPath $reg)) {
        throw 'First-run check did not cancel safely.'
    }
    Write-Host "Wizard $($main.Width)x$($main.Height), picker $($picker.Width)x$($picker.Height), default $initial, selected $preview, confirmed $confirmed, typed $typed"
    if ($initial -cne 'D:\YQDownloader') { throw 'Wrong first-run installation path.' }
    if ($picker.Width -lt $main.Width - 2 -or $picker.Height -le $main.Height) { throw 'Folder picker is too small.' }
    $expected=$drive+'YQDownloader'
    if ($preview -ne $expected -or $confirmed -ne $expected -or $typed -cne 'E:\YQDownloader') { throw 'Drive root was not completed.' }
    if (!$atDrive -or $repeat -ne $expected) { throw 'Reopening should show the drive and keep the product folder once.' }
    if ($virtual -ne $drive+$testId -or $custom -cne 'E:\自定义 位置\下载器' -or $cancelled -ne $custom) { throw 'Custom or cancelled selection changed the destination.' }
    return
}
if ($wizard.Folder() -ne $install) { throw 'Upgrade did not reuse the previous location.' }
$wizard.SetFolder($moveTarget)
$wizard.Click('立即安装')
$wizard.Click('否(&N)')
# The modal closes before Setup has finished handling the original click.
Start-Sleep -Milliseconds 350
Test-YQRegistration
if (Test-Path -LiteralPath "$moveTarget\YQ视频下载器.exe") { throw 'Declining to relocate changed the installation.' }

# A locked uninstall log must not leave a second copy or replace the
# previous registration. The user must be able to retry from the same page.
$lock=[IO.File]::Open("$install\maintenance\unins000.dat",'Open','Read','None')
try {
    $wizard.Click('立即安装')
    $wizard.Click('是(&Y)')
    $wizard.Click('确定')
    Start-Sleep -Milliseconds 350
    if (Test-Path -LiteralPath "$moveTarget\YQ视频下载器.exe") { throw 'Failed move installed a second copy.' }
    Test-YQRegistration
} finally { $lock.Dispose() }
$wizard.Click('立即安装')
$wizard.Click('是(&Y)')
$wizard.Click('关闭')
if (!$loader.WaitForExit(30000) -or $loader.ExitCode -ne 0) { throw 'Interactive relocation failed.' }
if ((Test-Path -LiteralPath "$install\YQ视频下载器.exe") -or (Test-Path -LiteralPath $expectedUninstaller)) {
    throw 'Relocation left the old application installed.'
}
Write-Host 'Verified interactive path change, cancellation, locked uninstall log and retry.'
