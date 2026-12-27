using System;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Text.RegularExpressions;

namespace YQDesktop
{
    // Only the native, single-file picker supplies executable paths. A
    // saved choice is pinned to the exact executable the user selected.
    internal sealed class LocalPlayer
    {
        [DllImport("kernel32.dll",CharSet=CharSet.Unicode,SetLastError=true)]
        private static extern bool GetBinaryType(string path, out uint type);
        [DllImport("shlwapi.dll",CharSet=CharSet.Unicode)]
        private static extern int AssocQueryString(uint flags, uint kind, string extension, string extra, StringBuilder output, ref uint length);

        private readonly string file, hash;
        private static readonly UTF8Encoding Utf8=new UTF8Encoding(false,true);
        private LocalPlayer(string path,string digest) { file=path; hash=digest; }
        internal string Name { get { return file==null ? "所选播放器不可用" : Path.GetFileName(file); } }

        private static bool LocalProgram(string path)
        {
            if (String.IsNullOrEmpty(path) || path.Length<7 || path.Length>32000 || path[1]!=':' || path[2]!='\\' ||
                path.IndexOfAny(new[]{'"','\0','\r','\n','/'})>=0 || path.IndexOf(':',2)>=0 ||
                !String.Equals(Path.GetExtension(path),".exe",StringComparison.OrdinalIgnoreCase) ||
                !String.Equals(Path.GetFullPath(path),path,StringComparison.OrdinalIgnoreCase) ||
                path.StartsWith(Environment.GetFolderPath(Environment.SpecialFolder.Windows)+@"\",StringComparison.OrdinalIgnoreCase) ||
                new DriveInfo(path.Substring(0,3)).DriveType!=DriveType.Fixed) return false;
            string name=Path.GetFileNameWithoutExtension(path);
            if (Regex.IsMatch(name,@"\A(cmd|powershell|pwsh|mshta|wscript|cscript|rundll32|regsvr32|explorer|msiexec|control|conhost|yqengine|YQ视频下载器)\z",
                RegexOptions.IgnoreCase|RegexOptions.CultureInvariant)) return false;
            for (string p=path;!String.IsNullOrEmpty(p);p=Path.GetDirectoryName(p))
                if ((File.GetAttributes(p) & FileAttributes.ReparsePoint)!=0) return false;
            uint type;
            return GetBinaryType(path,out type) && (type==0 || type==6);
        }
        private static string Digest(FileStream input)
        {
            using (var h=SHA256.Create()) return BitConverter.ToString(h.ComputeHash(input)).Replace("-","");
        }
        internal static LocalPlayer Select(string path)
        {
            try
            {
                if (!LocalProgram(path)) return null;
                using (var input=new FileStream(path,FileMode.Open,FileAccess.Read,FileShare.Read))
                    return new LocalPlayer(path,Digest(input));
            }
            catch (Exception) { return null; }
        }
        internal bool Available()
        {
            var current=Select(file);
            return current!=null && current.hash==hash;
        }
        internal static bool HasAssociation(string extension)
        {
            uint len=1024;
            var buffer=new StringBuilder((int)len);
            return AssocQueryString(0,2,extension,"open",buffer,ref len)==0 && buffer.Length>0;
        }
        internal ProcessStartInfo Command(string media)
        {
            if (!Path.IsPathRooted(media) || media.IndexOfAny(new[]{'"','\0','\n','\r'})>=0 ||
                !String.Equals(Path.GetFullPath(media),media,StringComparison.OrdinalIgnoreCase)) throw new InvalidDataException();
            return new ProcessStartInfo{FileName=file,WorkingDirectory=Path.GetDirectoryName(file),
                Arguments="\""+media+"\"",UseShellExecute=false,CreateNoWindow=true};
        }
        internal bool Launch(string media)
        {
            if (!LocalProgram(file)) return false;
            using (var input=new FileStream(file,FileMode.Open,FileAccess.Read,FileShare.Read))
            {
                if (Digest(input)!=hash) return false;
                using (var process=Process.Start(Command(media))) return process!=null;
            }
        }
        internal static LocalPlayer Load(string root)
        {
            string config=Path.Combine(root,ProfilePaths.Player);
            try
            {
                var info=new FileInfo(config);
                if (!info.Exists) return null;
                if (info.Length<=100000 && (info.Attributes&FileAttributes.ReparsePoint)==0)
                {
                    string[] lines=File.ReadAllLines(config,Utf8);
                    if (lines.Length==1 && lines[0]=="system") return null;
                    if (lines.Length==2 && Regex.IsMatch(lines[0],@"\A[0-9A-F]{64}\z") && lines[1].Length<32001 &&
                        lines[1].IndexOfAny(Path.GetInvalidPathChars())<0) return new LocalPlayer(lines[1],lines[0]);
                }
            }
            catch (Exception) { }
            return new LocalPlayer(null,null);
        }
        internal static void Reset(string root) { Store(root,"system"); }
        internal void Save(string root) { Store(root,hash+"\n"+file); }

        private static void Store(string root,string text)
        {
            if (HostChecks.Profile(root)!="profile-ok") throw new IOException();
            string config=Path.Combine(root,ProfilePaths.Player);
            bool exists=File.Exists(config);
            if (exists && (File.GetAttributes(config)&FileAttributes.ReparsePoint)!=0) throw new IOException();
            string part=config+"."+Guid.NewGuid().ToString("N")+".tmp";
            using (var stream=new FileStream(part,FileMode.CreateNew,FileAccess.Write,FileShare.None))
            using (var writer=new StreamWriter(stream,Utf8)) writer.Write(text);
            if (exists) File.Replace(part,config,null);
            else File.Move(part,config);
        }
    }
}
