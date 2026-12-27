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
        { ".mp4", ".m4v", ".webm", ".mkv", ".mov", ".flv", ".avi", ".mpg", ".mpeg", ".wmv", ".3gp", ".ogv", ".ts", ".m4a", ".mp3", ".flac", ".wav", ".opus", ".ogg", ".mka", ".aac", ".ac3", ".eac3" };
        private static readonly HashSet<string> AttachmentExtensions = new HashSet<string>(StringComparer.OrdinalIgnoreCase)
        { ".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif", ".srt", ".txt", ".ass", ".xml", ".json" };

        internal static bool CanOpenExtension(string extension, bool locate)
        {
            return MediaExtensions.Contains(extension) || (locate && AttachmentExtensions.Contains(extension));
        }

#if UITEST
        private string pickedTestFile, testHistoryAction, testHistoryValue;
#endif

        // The history page submits one operation at a time. These writes
        // have no resumable batch, so hold the exit guard until its own reply.
        private string historyWriteAction;
        private int historyWriteTicket;
        private bool HistoryWriting { get { return historyWriteAction != null; } }
        private const string HistoryWait = "请等待附件保存或本地记录更新完成。";

        private bool ProtectHistoryExit()
        {
            if (!HistoryWriting) return false;
            Note(HistoryWait);
            return true;
        }

        private void SendHistoryWrite(Dictionary<string,object> data, string action, string raw)
        {
            if (SearchClosing || HistoryWriting)
                RejectCommand(data,action,SearchClosing ? "请先完成退出确认。" : HistoryWait);
            else if (engine == null || blocked || retiring || !engine.Send(raw))
                RejectCommand(data,action,"引擎未连接或操作繁忙，请稍后重试。");
            else
            {
                historyWriteAction = action;
                historyWriteTicket = SearchNumber(data,"ticket");
            }
        }

        // The embedded page supplies a receipt ID only. A path may enter
        // the engine from this native picker, never from a page message.
        private void PickHistoryFile(Dictionary<string, object> data)
        {
            object value;
            string record = BiliSpace.Field(data, "record");
            if (record == null || !Regex.IsMatch(record, @"\A[a-f0-9]{64}\z") ||
                !data.TryGetValue("ticket", out value) || !(value is int)) return;
            int ticket = (int)value;
            if (SearchClosing || HistoryWriting)
            {
                RejectCommand(data,"historyRelink",SearchClosing ? "请先完成退出确认。" : HistoryWait);
                return;
            }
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
                        picker.Filter = "视频和音频|*.mp4;*.m4v;*.webm;*.mkv;*.mov;*.flv;*.avi;*.mpg;*.mpeg;*.wmv;*.3gp;*.ogv;*.ts;*.m4a;*.mp3;*.flac;*.wav;*.opus;*.ogg;*.mka;*.aac;*.ac3;*.eac3";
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
            SendHistoryWrite(data,"historyRelink",json.Serialize(new { action = "historyRelink", record, ticket, pickedFile = path }));
        }

        // Only the engine can issue this reply after checking the stored
        // receipt. Do not expose a general shell or clipboard command.
        private void HistoryResult(Dictionary<string, object> data, string raw)
        {
            string action = BiliSpace.Field(data, "reply");
            if (HistoryWriting && action == historyWriteAction && SearchNumber(data,"ticket") == historyWriteTicket)
                historyWriteAction = null;
            string value = BiliSpace.Field(data, "nativeValue");
            if (string.IsNullOrEmpty(value)) { Post(raw); return; }
            data.Remove("nativeValue");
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
                    if (!locate || !Path.IsPathRooted(value) ||
                        value.IndexOfAny(new[] { '"', '\r', '\n', '\0' }) >= 0 ||
                        !string.Equals(Path.GetFullPath(value), value, StringComparison.OrdinalIgnoreCase) ||
                        !CanOpenExtension(ext,locate) ||
                        !File.Exists(value) || (File.GetAttributes(value) & (FileAttributes.ReparsePoint | FileAttributes.Directory)) != 0)
                        throw new InvalidDataException();
#if UITEST
                    testHistoryAction = action; testHistoryValue = value;
#else
                    var start = new ProcessStartInfo {
                        FileName = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.Windows), "explorer.exe"),
                        Arguments = "/select,\"" + value + "\"", UseShellExecute = false
                    };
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
