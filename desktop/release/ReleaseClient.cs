using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Net;
using System.Net.Http;
using System.Security.Cryptography;
using System.Text;
using System.Text.RegularExpressions;
using System.Threading;
using System.Threading.Tasks;
using System.Web.Script.Serialization;

namespace YQDesktop
{
    // A server can advertise a version. It can't choose the executable URL,
    // install location, arguments, verification key or Windows command line.
    internal sealed class ReleaseInfo
    {
        internal const string Releases = "https://github.com/" + BuildInfo.Repository + "/releases";
        internal const string Manifest = Releases + "/latest/download/latest.json";
        internal const long MaximumSize = 512L * 1024 * 1024;
        internal readonly Version Version;
        internal readonly string Hash;
        internal readonly string Notes;
        internal readonly long Size;

        private ReleaseInfo(Version version, string hash, string notes, long size)
        {
            Version = version;
            Hash = hash;
            Notes = notes;
            Size = size;
        }

        internal string Name { get { return "YQVideoDownloader-Setup-" + Version + "-x64.exe"; } }
        internal string DownloadUrl { get { return Releases + "/download/v" + Version + "/" + Name; } }
        internal bool IsNew { get { return Version > new Version(BuildInfo.Version); } }

        internal static ReleaseInfo Read(byte[] data)
        {
            try
            {
                if (data == null || data.Length < 64 || data.Length > 24576) throw new InvalidDataException();
                var json = new JavaScriptSerializer { MaxJsonLength = 24576, RecursionLimit = 5 };
                var utf8 = new UTF8Encoding(false, true);
                var envelope = json.Deserialize<Dictionary<string, string>>(utf8.GetString(data));
                byte[] body = Convert.FromBase64String(envelope["payload"]);
                byte[] sign = Convert.FromBase64String(envelope["signature"]);
                using (var key = CngKey.Import(Convert.FromBase64String(BuildInfo.Verifier), CngKeyBlobFormat.GenericPublicBlob))
                using (var rsa = new RSACng(key))
                {
                    if (!rsa.VerifyData(body, sign, HashAlgorithmName.SHA256, RSASignaturePadding.Pkcs1))
                        throw new CryptographicException();
                }
                var fields = json.Deserialize<Dictionary<string, object>>(utf8.GetString(body));
                string ver = fields["version"] as string, hash = fields["sha256"] as string, notes = fields["notes"] as string;
                Version parsed;
                if (!object.Equals(fields["schema"], 1) || !object.Equals(fields["product"], BuildInfo.ProductId) ||
                    !object.Equals(fields["repository"], BuildInfo.Repository) || ver == null || hash == null || notes == null ||
                    !Regex.IsMatch(ver, @"\A\d{1,4}\.\d{1,4}\.\d{1,4}\z") || !Version.TryParse(ver, out parsed) ||
                    parsed.ToString(3) != ver || parsed < new Version(BuildInfo.Version) ||
                    !Regex.IsMatch(hash, @"\A[0-9a-f]{64}\z") || notes.Length > 2500 ||
                    !(fields["size"] is int)) throw new InvalidDataException();
                int size = (int)fields["size"];
                if (size < 1024 || size > MaximumSize) throw new InvalidDataException();
                return new ReleaseInfo(parsed,hash,notes,size);
            }
            catch (Exception e)
            {
                throw new InvalidDataException("版本信息不完整、版本过旧或签名校验失败，已停止更新。", e);
            }
        }

        private bool Matches(Stream stream)
        {
            if (stream.Length != Size) return false;
            using (var sha = SHA256.Create())
                return string.Equals(BitConverter.ToString(sha.ComputeHash(stream)).Replace("-", ""), Hash, StringComparison.OrdinalIgnoreCase);
        }

        internal bool Matches(string path)
        {
            using (var file = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read))
                return Matches(file);
        }

        internal void StartInstaller(string path)
        {
            // Re-check the bytes at the point of use and deny writers until
            // Windows has started the verified image. Never invoke a shell.
            using (var file = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read))
            {
                if (!Matches(file)) throw new InvalidDataException("安装包已更改，请重新下载。");
                using (var child = Process.Start(new ProcessStartInfo {
                    FileName = path, WorkingDirectory = Path.GetDirectoryName(path), UseShellExecute = false
                }))
                {
                    if (child == null) throw new IOException("无法启动安装程序。");
                }
            }
        }

        internal static void OpenPage()
        {
            using (Process.Start(new ProcessStartInfo(Releases + "/latest") { UseShellExecute = true })) { }
        }
    }

    internal sealed class ReleaseClient : IDisposable
    {
        private readonly HttpClient http;
        private const int Block = 128 * 1024;
        private const int StallSeconds = 40;

        internal ReleaseClient() : this(new HttpClientHandler
        {
            AllowAutoRedirect = false,
            UseCookies = false,
            UseDefaultCredentials = false,
            AutomaticDecompression = DecompressionMethods.None
        }) { }

        internal ReleaseClient(HttpMessageHandler handler)
        {
            http = new HttpClient(handler);
            http.Timeout = TimeSpan.FromSeconds(25);
            http.DefaultRequestHeaders.UserAgent.ParseAdd("YQVideoDownloader/" + BuildInfo.Version);
            http.DefaultRequestHeaders.CacheControl = new System.Net.Http.Headers.CacheControlHeaderValue { NoCache = true };
        }

        internal static bool Trusted(Uri u)
        {
            if (u == null || !u.IsAbsoluteUri || u.Scheme != "https" || u.Port != 443 || u.UserInfo != "" || u.Fragment != "") return false;
            switch (u.IdnHost.ToLowerInvariant())
            {
                case "github.com": return u.AbsolutePath.StartsWith("/" + BuildInfo.Repository + "/releases/",StringComparison.OrdinalIgnoreCase);
                case "release-assets.githubusercontent.com":
                case "objects.githubusercontent.com":
                case "github-releases.githubusercontent.com":
                case "github-production-release-asset-2e65be.s3.amazonaws.com": return true;
                default: return false;
            }
        }

        private async Task<HttpResponseMessage> Open(string url, CancellationToken cancel)
        {
            var uri = new Uri(url);
            for (int redirections = 0; redirections < 6; redirections++)
            {
                if (!Trusted(uri)) throw new InvalidDataException("下载地址未通过检查。");
                var response = await http.GetAsync(uri, HttpCompletionOption.ResponseHeadersRead, cancel).ConfigureAwait(false);
                if (response.StatusCode == HttpStatusCode.OK) return response;
                using (response)
                {
                    int code = (int)response.StatusCode;
                    if ((code == 301 || code == 302 || code == 303 || code == 307 || code == 308) && response.Headers.Location != null)
                    {
                        uri = new Uri(uri,response.Headers.Location);
                        continue;
                    }
                    if (code == 404) throw new ReleaseException("GitHub 暂时没有可用的正式版本，请稍后重试。");
                    if (code == 403 || code == 429) throw new ReleaseException("GitHub 暂时限制了下载请求，请稍后重试。");
                    throw new ReleaseException("版本服务返回异常（HTTP " + code + "），请稍后重试。");
                }
            }
            throw new ReleaseException("下载链接跳转次数过多。");
        }

        private async Task Transfer(string url, Stream output, long limit, bool exact, IProgress<long> progress, CancellationToken cancel)
        {
            using (var response = await Open(url,cancel).ConfigureAwait(false))
            using (var timeout = CancellationTokenSource.CreateLinkedTokenSource(cancel))
            using (timeout.Token.Register(response.Dispose))
            {
                var advertised = response.Content.Headers.ContentLength;
                if (advertised.HasValue && (advertised.Value > limit || (exact && advertised.Value != limit)))
                    throw new InvalidDataException("下载大小与发布清单不符，已停止下载。");
                long count = 0;
                var clock = Stopwatch.StartNew();
                byte[] buffer = new byte[Block];
                timeout.CancelAfter(TimeSpan.FromSeconds(StallSeconds));
                using (var input = await response.Content.ReadAsStreamAsync().ConfigureAwait(false))
                {
                    for (;;)
                    {
                        int n = await input.ReadAsync(buffer,0,Block,timeout.Token).ConfigureAwait(false);
                        if (n == 0) break;
                        count += n;
                        if (count > limit) throw new InvalidDataException("文件超出发布清单中的大小限制。");
                        await output.WriteAsync(buffer,0,n,timeout.Token).ConfigureAwait(false);
                        timeout.CancelAfter(TimeSpan.FromSeconds(StallSeconds));
                        if (progress != null && clock.ElapsedMilliseconds >= 100)
                        {
                            progress.Report(count);
                            clock.Restart();
                        }
                    }
                }
                timeout.Token.ThrowIfCancellationRequested();
                if (exact && count != limit) throw new InvalidDataException("安装包未下载完整，请重试。");
                if (progress != null) progress.Report(count);
            }
        }

        internal async Task<ReleaseInfo> Check(CancellationToken cancel)
        {
            using (var output = new MemoryStream())
            {
                await Transfer(ReleaseInfo.Manifest,output,24576,false,null,cancel).ConfigureAwait(false);
                return ReleaseInfo.Read(output.ToArray());
            }
        }

        private static bool VerifiedCopy(ReleaseInfo info, string path)
        {
            // An inaccessible file is still someone else's file. Leave it in
            // place and keep looking for a readable copy of this exact release.
            try { return (File.GetAttributes(path) & FileAttributes.ReparsePoint) == 0 && info.Matches(path); }
            catch (IOException) { return false; }
            catch (UnauthorizedAccessException) { return false; }
        }

        private static string FindCopy(ReleaseInfo info, string directory, string target, CancellationToken cancel)
        {
            if (VerifiedCopy(info, target)) return target;
            cancel.ThrowIfCancellationRequested();
            string prefix = Path.GetFileNameWithoutExtension(info.Name) + "-";
            string pattern = @"\A" + Regex.Escape(prefix) + @"[a-f0-9]{8}\.exe\z";
            foreach (var file in Directory.EnumerateFiles(directory, prefix + "????????.exe"))
            {
                cancel.ThrowIfCancellationRequested();
                if (Regex.IsMatch(Path.GetFileName(file), pattern, RegexOptions.IgnoreCase | RegexOptions.CultureInvariant)
                    && VerifiedCopy(info, file)) return file;
            }
            return null;
        }

        internal async Task<string> Download(ReleaseInfo info,string directory,IProgress<long> progress,CancellationToken cancel)
        {
            cancel.ThrowIfCancellationRequested();
            if (!Path.IsPathRooted(directory)) throw new IOException();
            Directory.CreateDirectory(directory);
            string target = Path.Combine(directory,info.Name);
            if (File.Exists(target))
            {
                var cached = await Task.Run(() => FindCopy(info, directory, target, cancel), cancel).ConfigureAwait(false);
                cancel.ThrowIfCancellationRequested();
                if (cached != null) return cached;
                // Keep a pre-existing file even when its name is identical.
                target = Path.Combine(directory,Path.GetFileNameWithoutExtension(info.Name) + "-" + Guid.NewGuid().ToString("N").Substring(0,8) + ".exe");
            }
            var temp = Path.Combine(directory,".yq-" + Guid.NewGuid().ToString("N") + ".partial");
            bool owned = false;
            try
            {
                using (var output = new FileStream(temp,FileMode.CreateNew,FileAccess.Write,FileShare.None,Block,true))
                {
                    owned = true;
                    await Transfer(info.DownloadUrl,output,info.Size,true,progress,cancel).ConfigureAwait(false);
                }
                cancel.ThrowIfCancellationRequested();
                if (!await Task.Run(() => info.Matches(temp),cancel).ConfigureAwait(false))
                    throw new InvalidDataException("安装包完整性校验失败，请重新下载。");
                cancel.ThrowIfCancellationRequested();
                File.Move(temp,target);
                owned = false;
                return target;
            }
            finally
            {
                if (owned)
                {
                    try { File.Delete(temp); }
                    catch (IOException) { }
                    catch (UnauthorizedAccessException) { }
                }
            }
        }

        internal static string Explain(Exception e)
        {
            if (e is InvalidDataException || e is ReleaseException) return e.Message;
            if (e is OperationCanceledException || e is ObjectDisposedException) return "连接超时，请稍后重试。";
            if (e is UnauthorizedAccessException) return "没有写入权限，请检查保存位置。";
            if (e is IOException) return "文件读写失败，请检查剩余空间或文件占用情况。";
            if (e is System.ComponentModel.Win32Exception) return "无法打开安装程序，请检查安装包是否可用。";
            return "无法连接 GitHub，请检查网络后重试。";
        }

        public void Dispose() { http.Dispose(); }
        private sealed class ReleaseException : Exception
        {
            internal ReleaseException(string text) : base(text) { }
        }
    }
}
