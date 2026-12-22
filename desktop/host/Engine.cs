using System;
using System.Collections.Concurrent;
using System.Diagnostics;
using System.IO;
using System.Text;
using System.Threading;
using System.Threading.Tasks;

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
        private int closing;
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
            byte[] body = Utf8.GetBytes(json);
            if (body.Length == 0 || body.Length > (gallery ? MaxGalleryFrame : MaxRequest) || commands.IsAddingCompleted) return false;
            try { return commands.TryAdd(body); }
            catch (InvalidOperationException) { return false; }
        }

        private void WriteLoop()
        {
            try
            {
                using (var pipe = new BinaryWriter(process.StandardInput.BaseStream, Utf8))
                {
                    foreach (byte[] data in commands.GetConsumingEnumerable())
                    {
                        pipe.Write(data.Length);
                        pipe.Write(data);
                        pipe.Flush();
                    }
                }
            }
            catch (IOException) { }
            catch (InvalidOperationException) { }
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
            finally
            {
                if (Volatile.Read(ref closing) == 0) disconnected();
            }
        }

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
            process.Dispose();
        }
    }
}
