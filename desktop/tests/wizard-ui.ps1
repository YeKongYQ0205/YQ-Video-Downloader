# Exercise only the child of the freshly compiled per-test Inno loader.
# No global keystrokes, desktop clicks or interaction with other installations.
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
    }
}
'@
}

$argsForSetup=@('/NORESTART',('/LOG="'+$testRoot+'\location-ui.log"'))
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
