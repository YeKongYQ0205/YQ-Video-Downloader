using System;
using System.Collections;
using System.Web.Script.Serialization;
using Frame = System.Collections.Generic.Dictionary<string, object>;

namespace YQDesktop
{
    internal static class EngineProtocol
    {
        private static bool HasText(Frame frame, string key)
        {
            object value;
            return frame.TryGetValue(key,out value) && !string.IsNullOrWhiteSpace(value as string);
        }

        private static bool ObjectList(object value)
        {
            var rows = value as IList;
            if (rows == null) return false;
            foreach (object row in rows) if (!(row is Frame)) return false;
            return true;
        }

        private static bool HistoryReplyValid(Frame frame)
        {
            if (!HasText(frame,"reply") || !frame.ContainsKey("ticket")) return false;
            object page, rows;
            switch ((string)frame["reply"])
            {
                // Only these native actions can carry a local path or URL.
                case "historyCopy": case "historyPlay": case "historyLocate":
                    return true;
                case "historyForget": case "historyAttach": case "historyRelink":
                    return !frame.ContainsKey("nativeValue");
                case "historyList":
                    // Empty pages may have null rows. Errors can omit the page.
                    if (frame.ContainsKey("nativeValue")) return false;
                    if (!frame.TryGetValue("history",out page)) return true;
                    return page is Frame && (!((Frame)page).TryGetValue("rows",out rows) || rows == null || ObjectList(rows));
                default:
                    return false;
            }
        }

        private static bool FieldsValid(Frame frame)
        {
            foreach (var entry in frame)
            {
                switch (entry.Key)
                {
                    case "id": case "reply": case "phase": case "mode": case "message": case "folder":
                    case "issue": case "record": case "nativeValue": case "liveID": case "livePlatform":
                        if (!(entry.Value is string)) return false;
                        break;
                    case "running": case "batch": case "completed": case "page": case "link":
                    case "searchCount": case "searchRunning": case "searchQueued": case "searchSaving":
                        if (!(entry.Value is int) || (int)entry.Value < 0) return false;
                        break;
                    case "ticket": // Settings previews use negative tickets.
                        if (!(entry.Value is int)) return false;
                        break;
                    case "notify": case "searchBusy": case "searchFailed": case "searchFrozen":
                        if (!(entry.Value is bool)) return false;
                        break;
                    case "items": case "episodes": case "covers": case "searchJobs": case "followFailures":
                        if (!ObjectList(entry.Value)) return false;
                        break;
                }
            }
            return true;
        }

        internal static bool TryRead(JavaScriptSerializer json, string raw, bool started, out Frame frame)
        {
            frame = null;
            try { frame = json.Deserialize<Frame>(raw); }
            catch (ArgumentException) { return false; }
            catch (InvalidOperationException) { return false; }
            catch (InvalidCastException) { return false; }
            catch (FormatException) { return false; }
            catch (OverflowException) { return false; }
            if (frame == null || !HasText(frame,"status") || !FieldsValid(frame)) return false;
            string status = (string)frame["status"];
            // sessionContext sends the initial folder before restoring jobs.
            if (!started && status != "idle" && status != "blocked") return false;
            if (status == "historyResult") return HistoryReplyValid(frame);
            if (frame.ContainsKey("nativeValue")) return false;
            bool identified = HasText(frame,"id");
            object value, rows;
            switch (status)
            {
                case "idle": case "preferences": case "folderOpened":
                    return HasText(frame,"folder");
                case "blocked": case "folderError":
                    return HasText(frame,"message");
                case "douyin":
                    return identified && frame.TryGetValue("douyin",out value) && value is Frame && HasText((Frame)value,"id");
                case "bili":
                    return identified && frame.TryGetValue("bili",out value) && value is Frame;
                case "catalog":
                    return identified && HasText(frame,"phase");
                case "searchQueue":
                    return HasText(frame,"phase");
                case "plan":
                    return frame.TryGetValue("plan",out value) && value is Frame;
                case "followState":
                    return identified && frame.TryGetValue("following",out value) && value is Frame &&
                        (!((Frame)value).TryGetValue("items",out rows) || ObjectList(rows));
                case "followRead":
                    return identified && frame.ContainsKey("page") && frame.ContainsKey("ticket");
                case "followNotice":
                    // Migrating saved preferences can fail before sign-in.
                    return HasText(frame,"message");
                case "live":
                    return identified && HasText(frame,"phase") && HasText(frame,"liveID") && HasText(frame,"livePlatform");
                case "done":
                    return identified && (!frame.ContainsKey("notify") || frame.ContainsKey("completed"));
                case "note": case "diagnostic": case "spaceSaved": case "episodeStatus":
                case "folderChoice": case "folderDraft": case "liveFolder": case "liveBatch":
                    return true;
                case "douyinCancel": case "followFolder": case "followBatch":
                case "preparing": case "queued": case "downloading": case "merging": case "retrying":
                case "reconnecting": case "pausing": case "paused": case "cancelling":
                case "failed": case "cleanup": case "removed":
                    return identified;
                default:
                    return false;
            }
        }
    }
}
