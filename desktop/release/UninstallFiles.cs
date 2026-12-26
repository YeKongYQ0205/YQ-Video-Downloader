using System;
using System.Collections.Generic;
using System.IO;
using System.Text.RegularExpressions;

namespace YQDesktop
{
    // Mirror the engine's private layout (batch_store.go and storage_windows.go).
    // Never read a destination out of a task, history entry or folder preference.
    internal sealed class UninstallFiles
    {
        private readonly List<string> files = new List<string>();
        private readonly List<string> folders = new List<string>();

        internal static bool Exists(string path, bool directory = true)
        {
            FileAttributes flags;
            try { flags = File.GetAttributes(path); }
            catch (DirectoryNotFoundException) { return false; }
            catch (FileNotFoundException) { return false; }
            if ((flags & FileAttributes.ReparsePoint) != 0 ||
                ((flags & FileAttributes.Directory) != 0) != directory) throw new IOException();
            return true;
        }

        private void AddFile(string path)
        {
            if (Exists(path, false)) files.Add(path);
        }

        // The engine never allows a download destination inside active/ or
        // batches/. Only parts/ is disposable as a tree, including staged media.
        private void AddParts(string path)
        {
            if (!Exists(path)) return;
            foreach (string file in Directory.EnumerateFiles(path)) AddFile(file);
            foreach (string folder in Directory.EnumerateDirectories(path)) AddParts(folder);
            folders.Add(path);
        }

        private void AddTask(string path)
        {
            if (!Exists(path)) return;
            AddParts(Path.Combine(path, "parts"));
            AddFile(Path.Combine(path, "task.json.tmp"));
            AddFile(Path.Combine(path, "task.json"));
            folders.Add(path);
        }

        internal void Collect(string root, bool settings, bool history)
        {
            AddTask(Path.Combine(root, "active"));
            if (settings) AddFile(Path.Combine(root, ProfilePaths.StartupTheme));
            // The retention preference belongs to the saved lists. Clearing
            // general preferences alone must not prune lists on the next run.
            string searches = Path.Combine(root, "search-results");
            if (Exists(searches))
            {
                foreach (string file in Directory.EnumerateFiles(searches))
                {
                    string name = Path.GetFileName(file);
                    if (Regex.IsMatch(name, @"\A(?:settings|[0-9]{8}-[0-9]{6}-[0-9a-f]{8})\.json(?:\.tmp)?\z") &&
                        (history || name.EndsWith(".tmp", StringComparison.Ordinal))) AddFile(file);
                }
                folders.Add(searches);
            }
            string batches = Path.Combine(root, "batches");
            if (Exists(batches))
            {
                foreach (string batch in Directory.EnumerateDirectories(batches))
                    if (Regex.IsMatch(Path.GetFileName(batch), @"\A[0-9]{8}-[0-9]{6}-[0-9a-f]{8}\z"))
                        AddTask(batch);
                folders.Add(batches);
            }
            foreach (string name in new[] { "folder.json", "follow-live.json", "recent-folders.json", "history.json" })
            {
                AddFile(Path.Combine(root, name + ".tmp"));
                if ((name == "folder.json" || name == "follow-live.json") ? settings : history) AddFile(Path.Combine(root, name));
            }
        }

        // Only automatic updates use this private cache. The installer chosen
        // in the download assistant and the user's download folders are separate.
        internal void CollectUpdates(string temp)
        {
            if (!Path.IsPathRooted(temp) || !Exists(temp)) return;
            string cache = Path.Combine(temp, "YQVideoDownloader");
            string updates = Path.Combine(cache, "Updates");
            if (!Exists(cache) || !Exists(updates)) return;
            foreach (string dir in Directory.EnumerateDirectories(updates))
            {
                string version = Path.GetFileName(dir);
                if (!Regex.IsMatch(version, @"\A[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}\z") || !Exists(dir)) continue;
                string package = @"\AYQVideoDownloader-Setup-" + Regex.Escape(version) + @"-x64(?:-[a-f0-9]{8})?\.exe\z";
                foreach (string file in Directory.EnumerateFiles(dir))
                {
                    string name = Path.GetFileName(file);
                    if (Regex.IsMatch(name, @"\A\.yq-[a-f0-9]{32}\.partial\z") || Regex.IsMatch(name, package))
                        AddFile(file);
                }
                folders.Add(dir);
            }
            folders.Add(updates);
            folders.Add(cache);
        }

        internal void Apply()
        {
            // Recheck parents after WebView2 initialization. Do not follow a
            // replaced link or recursively delete unexamined/new entries.
            foreach (string file in files)
            {
                CheckParents(Path.GetDirectoryName(file));
                if (Exists(file, false)) File.Delete(file);
            }
            foreach (string folder in folders)
            {
                CheckParents(folder);
                if (!Exists(folder)) continue;
                using (var contents = Directory.EnumerateFileSystemEntries(folder).GetEnumerator())
                    if (contents.MoveNext()) continue;
                Directory.Delete(folder, false);
            }
        }

        internal static void CheckParents(string folder)
        {
            for (var dir = new DirectoryInfo(folder); dir.Parent != null; dir = dir.Parent)
                Exists(dir.FullName);
        }
    }
}
