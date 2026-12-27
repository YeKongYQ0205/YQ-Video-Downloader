using System;
using System.Collections.Concurrent;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.Win32.SafeHandles;

namespace YQDesktop
{
    // Exactly one reader and one writer per process. In particular, closing
    // the window never cancels by deleting files: the engine sees stdin EOF.
    internal sealed class Engine : IDisposable
    {
        internal const int MaxRequest = 512 * 1024;
        internal const int MaxGalleryFrame = 2 * 1024 * 1024;
        private const int MaxResponse = 2 * 1024 * 1024;
        private static readonly Encoding Utf8 = new UTF8Encoding(false, true);
        private readonly BlockingCollection<byte[]> commands = new BlockingCollection<byte[]>(64);
        private readonly Process process;
        private readonly Action<string> frame;
        private readonly Action disconnected;
        private readonly Task reader;
        private readonly Task writer;
        private int closing, failed;
        internal int ProcessId { get { return process.Id; } }

        internal Engine(string bin, IntPtr owner, Action<string> frame, Action disconnected)
        {
            this.frame = frame;
            this.disconnected = disconnected;
            var info = new ProcessStartInfo
            {
                FileName = Path.Combine(bin, "YQEngine.exe"),
                WorkingDirectory = bin,
                Arguments = "--desktop --parent-window=" + owner.ToInt64().ToString(System.Globalization.CultureInfo.InvariantCulture),
                CreateNoWindow = true,
                UseShellExecute = false,
                RedirectStandardInput = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true
            };
#if UITEST
            info.FileName = Environment.GetEnvironmentVariable("YQ_TEST_ENGINE");
            info.Arguments = "-test.run=^TestDesktopHarness$";
            info.EnvironmentVariables["YQ_TEST_OWNER"] = owner.ToInt64().ToString();
            info.EnvironmentVariables["YQ_TEST_BIN"] = bin;
#endif
            process = Process.Start(info);
            // Do not display or log diagnostics that might contain a private URL.
            process.BeginErrorReadLine();
            writer = Task.Run((Action)WriteLoop);
            reader = Task.Run((Action)ReadLoop);
        }

        internal bool Send(string json, bool gallery = false)
        {
            if (Volatile.Read(ref closing) != 0 || Volatile.Read(ref failed) != 0) return false;
            byte[] body = Utf8.GetBytes(json);
            if (body.Length == 0 || body.Length > (gallery ? MaxGalleryFrame : MaxRequest)) return false;
            try { return commands.TryAdd(body); }
            catch (InvalidOperationException) { return false; }
        }

        // The engine can close stdin while stdout remains open. Either end
        // failing stops new commands and raises one disconnect for this process.
        private void DisconnectOnce()
        {
            if (Interlocked.Exchange(ref failed, 1) != 0 || Volatile.Read(ref closing) != 0) return;
            commands.CompleteAdding();
            disconnected();
        }

        // .NET Framework FileStream silently accepts ERROR_NO_DATA when the
        // child closes stdin. Check the synchronous pipe write itself.
        [DllImport("kernel32.dll")]
        private static extern bool WriteFile(SafeFileHandle pipe, byte[] data, int size, out int written, IntPtr overlapped);

        private static bool WritePart(SafeFileHandle pipe, byte[] data)
        {
            int written;
            return WriteFile(pipe, data, data.Length, out written, IntPtr.Zero) && written == data.Length;
        }

        private void WriteLoop()
        {
            try
            {
                using (var input = process.StandardInput.BaseStream)
                {
                    var pipe = input as FileStream;
                    if (pipe == null) { DisconnectOnce(); return; }
                    var handle = pipe.SafeFileHandle;
                    foreach (byte[] data in commands.GetConsumingEnumerable())
                    {
                        if (!WritePart(handle, BitConverter.GetBytes(data.Length)) || !WritePart(handle, data))
                        {
                            DisconnectOnce();
                            break;
                        }
                    }
                }
            }
            catch (IOException) { DisconnectOnce(); }
            catch (InvalidOperationException) { DisconnectOnce(); }
        }

        private void ReadLoop()
        {
            try
            {
                using (var pipe = new BinaryReader(process.StandardOutput.BaseStream, Utf8))
                {
                    for (;;)
                    {
                        int n = pipe.ReadInt32();
                        if (n <= 0 || n > MaxResponse) break;
                        byte[] data = pipe.ReadBytes(n);
                        if (data.Length != n) break;
                        if (Volatile.Read(ref closing) == 0) frame(Utf8.GetString(data));
                    }
                }
            }
            catch (IOException) { }
            catch (InvalidOperationException) { }
            catch (DecoderFallbackException) { }
            finally { DisconnectOnce(); }
        }

        internal bool ExitedOnDispose { get; private set; }
        internal bool HasExited
        {
            get
            {
                try { return process.HasExited; }
                catch (InvalidOperationException) { return false; }
                catch (System.ComponentModel.Win32Exception) { return false; }
            }
        }

        internal void EndCommands() { commands.CompleteAdding(); }

        public void Dispose()
        {
            if (Interlocked.Exchange(ref closing, 1) != 0) return;
            commands.CompleteAdding();
            try
            {
                // Allow the checkpoint and active child processes to settle.
                // Only terminate the specific process this window created.
                if (!process.WaitForExit(6000))
                {
                    process.Kill();
                    process.WaitForExit(1200);
                }
            }
            catch (InvalidOperationException) { }
            catch (System.ComponentModel.Win32Exception) { }
            try
            {
                if (Task.WaitAll(new[] { reader, writer }, 1500)) commands.Dispose();
            }
            catch (AggregateException) { }
            ExitedOnDispose=HasExited;
            process.Dispose();
        }
    }
}
