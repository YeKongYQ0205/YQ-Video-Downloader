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
        private const string BatchId = @"[0-9]{8}-[0-9]{6}-[0-9a-f]{8}";
        private readonly List<string> files = new List<string>();
        private readonly List<string> folders = new List<string>();
        private readonly HashSet<string> taskMarkers = new HashSet<string>(StringComparer.Ordinal);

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
            foreach (string file in Directory.EnumerateFiles(path))
                if (IsTaskMarker(file))
                {
                    taskMarkers.Add(file);
                    files.Add(file);
                }
            folders.Add(path);
        }

        // Interrupted cleanup can leave just the marker, without task.json.
        // Accept only the exact format written by storage_windows.go. Never
        // open a checkpoint or use any saved destination as a path.
        private static bool IsTaskMarker(string file)
        {
            Match name = Regex.Match(Path.GetFileName(file), @"\A(" + BatchId + @")\.(cancelled|completed\.json(?:\.tmp)?)\z");
            if (!name.Success) return false;
            string id = name.Groups[1].Value;
            string folder = Path.GetFileName(Path.GetDirectoryName(file));
            if ((folder != "active" && folder != id) || !Exists(file, false)) return false;
            using (var stream = File.OpenRead(file))
            {
                if (name.Groups[2].Value == "cancelled") return stream.Length == 0;
                if (stream.Length == 0 || stream.Length > 8192) return false;
                using (var reader = new StreamReader(stream, System.Text.Encoding.ASCII, false))
                {
                    Match record = Regex.Match(reader.ReadToEnd(), @"\A\{""id"":""(" + BatchId +
                        @")"",(?:""destination"":""[0-9a-fA-F]{64}"",)?""links"":[1-9][0-9]{0,3}," +
                        @"""finished"":\[[1-9][0-9]{0,3}(?:,[1-9][0-9]{0,3})*\],""completed"":[1-9][0-9]*\}\z");
                    return record.Success && record.Groups[1].Value == id;
                }
            }
        }

        internal void Collect(string root, bool settings, bool history)
        {
            AddTask(Path.Combine(root, "active"));
            if (settings)
            {
                AddFile(Path.Combine(root, ProfilePaths.StartupTheme));
                AddFile(Path.Combine(root, ProfilePaths.Player));
                foreach (var candidate in Directory.EnumerateFiles(root, ProfilePaths.Player + ".*.tmp"))
                    if (Regex.IsMatch(Path.GetFileName(candidate),@"\Alocal-player\.txt\.[0-9a-f]{32}\.tmp\z")) AddFile(candidate);
            }
            // The retention preference belongs to the saved lists. Clearing
            // general preferences alone must not prune lists on the next run.
            string searches = Path.Combine(root, "search-results");
            if (Exists(searches))
            {
                foreach (string file in Directory.EnumerateFiles(searches))
                {
                    string name = Path.GetFileName(file);
                    if (Regex.IsMatch(name, @"\A(?:settings\.json|" + BatchId + @"\.(?:json|picks|queue))(?:\.tmp)?\z") &&
                        (history || name.EndsWith(".tmp", StringComparison.Ordinal) ||
                         name.EndsWith(".queue", StringComparison.Ordinal))) AddFile(file);
                }
                folders.Add(searches);
            }
            string batches = Path.Combine(root, "batches");
            if (Exists(batches))
            {
                foreach (string batch in Directory.EnumerateDirectories(batches))
                    if (Regex.IsMatch(Path.GetFileName(batch), @"\A" + BatchId + @"\z"))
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
                if (Exists(file, false) && (!taskMarkers.Contains(file) || IsTaskMarker(file))) File.Delete(file);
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
