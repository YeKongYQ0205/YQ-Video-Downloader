using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Text.RegularExpressions;
using System.Windows.Forms;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private static readonly HashSet<string> MediaExtensions = new HashSet<string>(StringComparer.OrdinalIgnoreCase)
        { ".mp4", ".m4v", ".webm", ".mkv", ".mov", ".flv", ".avi", ".mpg", ".mpeg", ".wmv", ".3gp", ".ogv", ".ts", ".m4a", ".mp3" };
        private static readonly HashSet<string> AttachmentExtensions = new HashSet<string>(StringComparer.OrdinalIgnoreCase)
        { ".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif", ".srt", ".txt" };

#if UITEST
        private string pickedTestFile, testHistoryAction, testHistoryValue;
#endif

        // The embedded page supplies a receipt ID only. A path may enter
        // the engine from this native picker, never from a page message.
        private void PickHistoryFile(Dictionary<string, object> data)
        {
            object value;
            string record = BiliSpace.Field(data, "record");
            if (record == null || !Regex.IsMatch(record, @"\A[a-f0-9]{64}\z") ||
                !data.TryGetValue("ticket", out value) || !(value is int)) return;
            int ticket = (int)value;
            string path = null;
            if (!picking && engine != null && !blocked)
            {
                picking = true;
                try
                {
#if UITEST
                    path = pickedTestFile;
                    pickedTestFile = null;
#else
                    using (var picker = new OpenFileDialog())
                    {
                        picker.Title = "选择移动后的成品";
                        picker.CheckFileExists = true;
                        picker.CheckPathExists = true;
                        picker.Multiselect = false;
                        picker.RestoreDirectory = true;
                        picker.DereferenceLinks = false;
                        picker.Filter = "视频和音频|*.mp4;*.m4v;*.webm;*.mkv;*.mov;*.flv;*.avi;*.mpg;*.mpeg;*.wmv;*.3gp;*.ogv;*.ts;*.m4a;*.mp3";
                        if (picker.ShowDialog(this) == DialogResult.OK) path = picker.FileName;
                    }
#endif
                }
                catch (Exception)
                {
                    Send(new { status = "historyResult", reply = "historyRelink", record, ticket, message = "文件选择窗口未能打开，请重试。" });
                    return;
                }
                finally { picking = false; }
            }
            if (string.IsNullOrEmpty(path))
            {
                Send(new { status = "historyResult", reply = "historyRelink", record, ticket, cancelled = true });
                return;
            }
            if (engine == null || !engine.Send(json.Serialize(new { action = "historyRelink", record, ticket, pickedFile = path })))
                Send(new { status = "historyResult", reply = "historyRelink", record, ticket, message = "未连接下载引擎，请重新连接后再试。" });
        }

        // Only the engine can issue this reply after checking the stored
        // receipt. Do not expose a general shell or clipboard command.
        private void HistoryResult(Dictionary<string, object> data, string raw)
        {
            string value = BiliSpace.Field(data, "nativeValue");
            if (string.IsNullOrEmpty(value)) { Post(raw); return; }
            data.Remove("nativeValue");
            string action = BiliSpace.Field(data, "reply");
            try
            {
                if (action == "historyCopy")
                {
                    Uri address;
                    if (!Uri.TryCreate(value, UriKind.Absolute, out address) || !string.IsNullOrEmpty(address.UserInfo) ||
                        (address.Scheme != "https" && address.Scheme != "http")) throw new InvalidDataException();
#if UITEST
                    testHistoryAction = action; testHistoryValue = value;
#else
                    Clipboard.SetText(value, TextDataFormat.UnicodeText);
#endif
                }
                else
                {
                    bool locate = action == "historyLocate";
                    string ext = Path.GetExtension(value);
                    if ((!locate && action != "historyPlay") || !Path.IsPathRooted(value) ||
                        value.IndexOfAny(new[] { '"', '\r', '\n', '\0' }) >= 0 ||
                        !string.Equals(Path.GetFullPath(value), value, StringComparison.OrdinalIgnoreCase) ||
                        (!MediaExtensions.Contains(ext) && !(locate && AttachmentExtensions.Contains(ext))) ||
                        !File.Exists(value) || (File.GetAttributes(value) & (FileAttributes.ReparsePoint | FileAttributes.Directory)) != 0)
                        throw new InvalidDataException();
#if UITEST
                    testHistoryAction = action; testHistoryValue = value;
#else
                    var start = locate ? new ProcessStartInfo {
                        FileName = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.Windows), "explorer.exe"),
                        Arguments = "/select,\"" + value + "\"", UseShellExecute = false
                    } : new ProcessStartInfo { FileName = value, Verb = "open", UseShellExecute = true };
                    using (Process launched = Process.Start(start)) { }
#endif
                }
            }
            catch (Exception)
            {
                data["message"] = action == "historyCopy" ? "无法复制链接，请稍后重试。" :
                    action == "historyLocate" ? "无法定位文件，请刷新后检查保存位置。" : "无法播放该文件，请检查文件和系统默认播放器。";
            }
            Send(data);
        }
    }
}
