using System;
using System.Diagnostics;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Threading;
using Microsoft.Win32;
using Microsoft.Win32.SafeHandles;

namespace YQDesktop
{
    internal static class HostChecks
    {
        [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
        private static extern SafeFileHandle CreateFile(string name, uint access, uint share, IntPtr security, uint creation, uint flags, IntPtr template);

        internal static string SystemCheck(bool rendererReady)
        {
            if (!Environment.Is64BitProcess || Environment.OSVersion.Version.Build < 22000) return "os-unsupported";
            using (var key = Registry.LocalMachine.OpenSubKey(@"SOFTWARE\Microsoft\NET Framework Setup\NDP\v4\Full"))
            {
                if (key == null || Convert.ToInt32(key.GetValue("Release",0)) < 528040) return "framework-old";
            }
            return rendererReady ? "system-ok" : "runtime-unavailable";
        }

        internal static string Profile(string directory)
        {
            try
            {
                var info = new DirectoryInfo(directory);
                if (!info.Exists || (info.Attributes & FileAttributes.ReparsePoint) != 0) return "profile-denied";
                // FILE_LIST_DIRECTORY | FILE_ADD_FILE. This query creates no files.
                using (var dir = CreateFile(directory, 3, 7, IntPtr.Zero, 3, 0x02200000, IntPtr.Zero))
                    return dir.IsInvalid ? "profile-denied" : "profile-ok";
            }
            catch (Exception) { return "profile-denied"; }
        }

        private static string Pin(string name)
        {
            using (var stream = Assembly.GetExecutingAssembly().GetManifestResourceStream("host.tool-pins"))
            using (var reader = new StreamReader(stream))
            {
                string line;
                while ((line=reader.ReadLine())!=null)
                    if (line.Length == 64 + 9 + name.Length && line.Substring(64) == "  native/" + name) return line.Substring(0,64);
            }
            return "";
        }
        internal static string Tool(string key, string bin, CancellationToken cancel)
        {
            string name = key=="downloader" ? "yt-dlp.exe" : key=="muxer" ? "ffmpeg.exe" : key=="probe" ? "ffprobe.exe" : null;
            if (name==null) return "not-checked";
            string path = Path.Combine(bin,name);
            if (!File.Exists(path)) return "tool-missing";
            try
            {
                if ((File.GetAttributes(path) & (FileAttributes.Directory | FileAttributes.ReparsePoint)) != 0) return "tool-mismatch";
                using (var file = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read, 65536, FileOptions.SequentialScan))
                using (var sha = SHA256.Create())
                {
                    byte[] buf = new byte[256*1024];
                    int n;
                    while ((n=file.Read(buf,0,buf.Length))!=0)
                    {
                        if (cancel.IsCancellationRequested) return "cancelled";
                        sha.TransformBlock(buf,0,n,null,0);
                    }
                    sha.TransformFinalBlock(buf,0,0);
                    if (!String.Equals(BitConverter.ToString(sha.Hash).Replace("-",""),Pin(name),StringComparison.OrdinalIgnoreCase))
                        return "tool-mismatch";
                    if (cancel.IsCancellationRequested) return "cancelled";
                    var start = new ProcessStartInfo {
                        FileName = path, WorkingDirectory = bin, CreateNoWindow = true, UseShellExecute = false,
                        RedirectStandardOutput = true, RedirectStandardError = true, RedirectStandardInput=true,
                        Arguments = key=="downloader" ? "--ignore-config --no-plugin-dirs --no-cache-dir --version" : "-version"
                    };
                    start.EnvironmentVariables.Remove("FFREPORT");
                    return RunTool(start,cancel,7000);
                }
            }
            catch (Exception) { return "tool-failed"; }
        }
        internal static string RunTool(ProcessStartInfo start,CancellationToken cancel,int timeout)
        {
            if (cancel.IsCancellationRequested) return "cancelled";
            try
            {
                using (var proc = Process.Start(start))
                {
                    proc.StandardInput.Close();
                    proc.BeginOutputReadLine();
                    proc.BeginErrorReadLine();
                    var clock=Stopwatch.StartNew();
                    while (!proc.WaitForExit(100))
                    {
                        if (!cancel.IsCancellationRequested && clock.ElapsedMilliseconds < timeout) continue;
                        if (!proc.HasExited) proc.Kill();
                        proc.WaitForExit(1200);
                        return cancel.IsCancellationRequested ? "cancelled" : "tool-timeout";
                    }
                    return proc.ExitCode==0 ? "tool-ok" : "tool-failed";
                }
            }
            catch (Exception) { return "tool-failed"; }
        }
    }
}
