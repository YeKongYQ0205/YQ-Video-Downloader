using System;
using System.Drawing;
using System.IO;
using System.Windows.Forms;

namespace YQDesktop
{
    // Keep this dialog independent of WebView2. It must also run when a
    // managed WebView assembly or the browser runtime cannot be loaded.
    internal static class StartupDiagnostic
    {
        internal static string MissingComponent(string bin)
        {
            foreach (string dll in new[] { "Microsoft.Web.WebView2.Core.dll", "Microsoft.Web.WebView2.WinForms.dll", "WebView2Loader.dll" })
                if (!File.Exists(Path.Combine(bin,dll))) return "runtime-missing";
            return "";
        }

        internal static string Save(IWin32Window owner,string report)
        {
            using (var dialog = new SaveFileDialog { Title="保存脱敏诊断报告", Filter="UTF-8 文本文件 (*.txt)|*.txt",
                DefaultExt="txt", AddExtension=true, RestoreDirectory=true, CheckPathExists=true,
                FileName="YQ诊断报告-"+DateTime.Now.ToString("yyyyMMdd-HHmmss")+".txt" })
            {
                if (dialog.ShowDialog(owner)!=DialogResult.OK) return "save-cancelled";
                if (!String.Equals(Path.GetExtension(dialog.FileName),".txt",StringComparison.OrdinalIgnoreCase)) return "write-failed";
                DiagnosticBook.Write(dialog.FileName,report);
                return "saved";
            }
        }

        internal static DialogResult Show(IWin32Window owner,string code,bool waiting)
        {
            CheckResult result=DiagnosticBook.Result(code=="profile-denied"?"profile":"system",code);
            string report=DiagnosticBook.Report(new[]{result});
#if UITEST
            Program.Error(report);
            return DialogResult.Cancel;
#else
            using (var dialog=new Form { Text=Program.Name+" · 启动诊断", ShowInTaskbar=owner==null, StartPosition=FormStartPosition.CenterScreen,
                MinimizeBox=false, MaximizeBox=false, AutoScaleMode=AutoScaleMode.Dpi, ClientSize=new Size(582,322),
                MinimumSize=new Size(530,345), Font=SystemFonts.MessageBoxFont, Padding=new Padding(18) })
            using (var heading=new Font("Microsoft YaHei UI",13,FontStyle.Bold))
            {
                var layout=new TableLayoutPanel{Dock=DockStyle.Fill,ColumnCount=1,RowCount=4};
                layout.ColumnStyles.Add(new ColumnStyle(SizeType.Percent,100));
                layout.RowStyles.Add(new RowStyle(SizeType.AutoSize));
                layout.RowStyles.Add(new RowStyle(SizeType.Percent,100));
                layout.RowStyles.Add(new RowStyle(SizeType.AutoSize));
                layout.RowStyles.Add(new RowStyle(SizeType.AutoSize));
                layout.Controls.Add(new Label{Text=result.title,AutoSize=true,Font=heading,Margin=new Padding(0,0,0,12)},0,0);
                var details=new TextBox {ReadOnly=true,Multiline=true,Dock=DockStyle.Fill,Text=result.detail,AccessibleName="处理建议",
                    ScrollBars=ScrollBars.Vertical,BackColor=SystemColors.Window,BorderStyle=BorderStyle.FixedSingle};
                layout.Controls.Add(details,0,1);
                var hint=new Label{Text="报告仅保存在本机。",AutoSize=true,Margin=new Padding(0,8,0,8)};
                layout.Controls.Add(hint,0,2);
                var controls=new FlowLayoutPanel{AutoSize=true,Dock=DockStyle.Fill,FlowDirection=FlowDirection.RightToLeft};
                var close=new Button{AutoSize=true,Text="关闭程序",DialogResult=DialogResult.Cancel};
                var retry=new Button{AutoSize=true,Text=waiting?"继续等待":"重试",DialogResult=waiting?DialogResult.Ignore:DialogResult.Retry};
                var preview=new Button{AutoSize=true,Text="预览简要报告"};
                var save=new Button{AutoSize=true,Text="保存简要报告",Enabled=false};
                preview.Click+=delegate{
                    save.Enabled=!save.Enabled;
                    details.Text=save.Enabled?report:result.detail;
                    preview.Text=save.Enabled?"查看建议":"预览简要报告";
                    details.AccessibleName=save.Enabled?"简要报告":"处理建议";
                };
                save.Click+=delegate{
                    try{
                        string phase=Save(dialog,report);
                        hint.Text=phase=="saved"?"已保存本地报告。":phase=="save-cancelled"?"已取消保存。":"请另选文件名并使用 .txt 格式。";
                    }catch(Exception){hint.Text="无法保存，请选择可写目录和未使用的文件名。";}
                };
                controls.Controls.AddRange(new Control[]{close,retry,save,preview});
                layout.Controls.Add(controls,0,3);
                dialog.Controls.Add(layout);
                dialog.AcceptButton=retry;
                dialog.CancelButton=close;
                return owner==null ? dialog.ShowDialog() : dialog.ShowDialog(owner);
            }
#endif
        }
    }
}
