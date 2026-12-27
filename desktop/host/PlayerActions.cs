using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.Diagnostics;
using System.IO;
using System.Text.RegularExpressions;
using System.Threading.Tasks;
using System.Windows.Forms;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        private sealed class PlaybackRequest
        {
            internal string record;
            internal int ticket;
            internal LocalPlayer player;
        }
        private PlaybackRequest playback;

        private string PickPlayer()
        {
#if UITEST
            return Environment.GetEnvironmentVariable("YQ_TEST_PLAYER");
#else
            using (var dialog=new OpenFileDialog { Title="选择已安装的本地播放器", Filter="播放器程序 (*.exe)|*.exe",
                Multiselect=false,CheckFileExists=true,CheckPathExists=true,RestoreDirectory=true,DereferenceLinks=false })
                return dialog.ShowDialog(this)==DialogResult.OK ? dialog.FileName : null;
#endif
        }

        private void DescribePlayer(string message)
        {
            var player=LocalPlayer.Load(Program.Profile);
            Send(new {status="player",custom=player!=null,name=player==null?"系统默认播放器":player.Name,message});
        }

        private async void ChangePlayer(bool reset)
        {
            if (picking) return;
            picking=true;
            string message="";
            try
            {
                if (reset) LocalPlayer.Reset(Program.Profile);
                else
                {
                    var path=PickPlayer();
                    if (!String.IsNullOrEmpty(path))
                    {
                        var choice=await Task.Run(()=>LocalPlayer.Select(path));
                        if (closing) return;
                        if (choice==null) message="请选择已安装在本地固定磁盘上的有效播放器程序。";
                        else choice.Save(Program.Profile);
                    }
                }
            }
            catch (Exception) { message="无法保存播放器设置，请检查本地资料目录和文件权限。"; }
            finally {picking=false;}
            if (!closing) DescribePlayer(message);
        }

        private async void RequestPlayback(Dictionary<string,object> data)
        {
            string record=BiliSpace.Field(data,"record"), mode=BiliSpace.Field(data,"mode") ?? "";
            object value;
            if (record==null || !Regex.IsMatch(record,@"\A[a-f0-9]{64}\z") || !data.TryGetValue("ticket",out value) || !(value is int)) return;
            int ticket=(int)value;
            int current=generation;
            Action<string> fail=message=>Send(new {status="historyResult",reply="historyPlay",ticket,record,message,cancelled=message==""});
            foreach (string key in data.Keys)
                if (key!="action" && key!="mode" && key!="record" && key!="ticket") {fail("播放请求包含无效参数。");return;}
            if (mode!="" && mode!="once" && mode!="system"){fail("请选择可用的播放方式。");return;}
            if (playback!=null || picking){fail("正在核对另一项记录，请稍候。");return;}
            LocalPlayer selected=null;
            if (mode=="once")
            {
                picking=true;
                try
                {
                    string path=PickPlayer();
                    if (String.IsNullOrEmpty(path)){fail("");return;}
                    selected=await Task.Run(()=>LocalPlayer.Select(path));
                    if (selected==null){fail("请选择本地固定磁盘上的有效播放器程序。");return;}
                }
                catch (Exception) {fail("无法选择播放器，请重试。");return;}
                finally {picking=false;}
            }
            else if (mode=="") selected=LocalPlayer.Load(Program.Profile);
            if (closing || current!=generation || engine==null || blocked || retiring){fail("下载引擎不可用，请重新连接。");return;}
            playback=new PlaybackRequest {record=record,ticket=ticket,player=selected};
            if (!engine.Send(json.Serialize(new {action="historyPlay",ticket,record})))
            {
                playback=null;
                fail("操作繁忙，请稍后重试。");
            }
        }

        private async void PlayVerified(Dictionary<string,object> data)
        {
            object ticket;
            var requested=playback;
            if (requested==null || !data.TryGetValue("ticket",out ticket) || !object.Equals(ticket,requested.ticket) ||
                BiliSpace.Field(data,"record")!=requested.record) return;
            string file=BiliSpace.Field(data,"nativeValue");
            data.Remove("nativeValue");
            if (String.IsNullOrEmpty(file)){playback=null;Send(data);return;}
            int current=generation;
            string error="";
            try
            {
                if (!Path.IsPathRooted(file) || !String.Equals(Path.GetFullPath(file),file,StringComparison.OrdinalIgnoreCase) ||
                    file.IndexOfAny(new[]{'"','\r','\n','\0'})>=0 || !CanOpenExtension(Path.GetExtension(file),false)) throw new InvalidDataException();
                bool safe=await Task.Run(()=>File.Exists(file) && (File.GetAttributes(file)&(FileAttributes.Directory|FileAttributes.ReparsePoint))==0);
                if (current!=generation || closing || playback!=requested) return;
                if (!safe) error="媒体文件离线或已变化，请刷新并重新核对文件。";
                else
                {
                    const string unavailable="所选播放器已移动、更新或不可用。请重新选择，或在菜单中使用系统默认播放。";
#if UITEST
                    if (requested.player!=null && !requested.player.Available()) error=unavailable;
                    else
                    {
                        testHistoryAction="historyPlay";
                        testHistoryValue=file;
                        Environment.SetEnvironmentVariable("YQ_TEST_PLAY_METHOD",requested.player==null?"system":requested.player.Name);
                    }
#else
                    if (requested.player!=null)
                    {
                        if (!await Task.Run(()=>requested.player.Launch(file))) error=unavailable;
                    }
                    else
                    {
                        using (Process launched=Process.Start(new ProcessStartInfo{FileName=file,Verb="open",UseShellExecute=true})) { }
                    }
#endif
                }
            }
            catch (Win32Exception ex)
            {
                error=ex.NativeErrorCode==1155 || ex.NativeErrorCode==31 ? "系统没有为此格式关联播放器。请使用其他播放器打开。" :
                    "播放器未能启动，请检查程序权限或改用其他播放器。";
            }
            catch (FileNotFoundException){error="未找到文件或播放器。请刷新记录并检查播放器设置。";}
            catch (Exception){error="无法请求播放。请检查原文件或重新选择播放器。";}
            if (closing || generation!=current || playback!=requested) return;
            playback=null;
            if (error!="") data["message"]=error;
            Send(data);
        }
    }
}
