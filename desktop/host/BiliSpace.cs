using System;
using System.Collections.Generic;
using System.Globalization;
using System.Security.Cryptography;
using System.Text;
using System.Text.RegularExpressions;

namespace YQDesktop
{
    // The UI can request a named read and numeric IDs, never a URL, verb or
    // credentials. Personal endpoints always use the verified session owner.
    internal static class BiliSpace
    {
        private static readonly int[] Mix = { 46,47,18,2,53,8,23,32,15,50,10,31,58,3,45,35,
            27,43,5,49,33,9,42,19,29,28,14,39,12,38,41,13 };

        internal static string Field(Dictionary<string, object> data, string name)
        {
            object value;
            return data != null && data.TryGetValue(name, out value) ? value as string : null;
        }

        internal static bool ValidId(string value)
        {
            return value != null && Regex.IsMatch(value, @"\A[1-9][0-9]{0,15}\z");
        }

        // WBI uses the two public image names from nav. The digest only
        // accompanies this single read and never enters the main window.
        private static string ArchivePath(string mid, string tid, int page, string images, string keyword, string order)
        {
            if (!Regex.IsMatch(images ?? "", @"\A[a-fA-F0-9]{64}\z")) return null;
            if (string.IsNullOrEmpty(order)) order = "pubdate";
            if (order != "pubdate" && order != "click") return null;
            keyword = (keyword ?? "").Trim();
            if (keyword.Length > 64 || Regex.IsMatch(keyword, @"[\x00-\x1f\x7f]")) return null;
            var term = Regex.Replace(keyword, @"[!'()*]", "");
            if (keyword.Length > 0 && term.Trim().Length == 0) return null;
            var mix = new StringBuilder();
            foreach (int i in Mix) mix.Append(images[i]);
            string query = (term.Length > 0 ? "keyword=" + Uri.EscapeDataString(term) + "&" : "") +
                "mid=" + mid + "&order=" + order + "&pn=" + page + "&ps=20&tid=" + tid +
                "&wts=" + DateTimeOffset.UtcNow.ToUnixTimeSeconds().ToString(CultureInfo.InvariantCulture);
            using (var md5 = MD5.Create())
            {
                byte[] digest = md5.ComputeHash(Encoding.ASCII.GetBytes(query + mix.ToString()));
                return "/x/space/wbi/arc/search?" + query + "&w_rid=" +
                    BitConverter.ToString(digest).Replace("-", "").ToLowerInvariant();
            }
        }

        internal static string PathFor(string kind, string owner, string id, string filter, int page,
            string cursor, string images, string keyword = null, string order = null)
        {
            if (!ValidId(owner) || page < 1 || page > 100000) return null;
            string paging = "&pn=" + page + "&ps=20";
            switch (kind)
            {
                case "folders": return "/x/v3/fav/folder/created/list-all?up_mid=" + owner;
                case "collected": return "/x/v3/fav/folder/collected/list?up_mid=" + owner + paging;
                case "favorites":
                    return ValidId(id) ? "/x/v3/fav/resource/list?media_id=" + id + paging + "&platform=web" : null;
                case "season":
                    return ValidId(id) ? "/x/space/fav/season/list?season_id=" + id + paging : null;
                case "anime":
                case "drama":
                    return "/x/space/bangumi/follow/list?vmid=" + owner + "&type=" +
                        (kind == "anime" ? "1" : "2") + "&pn=" + page + "&ps=15";
                case "later": return "/x/v2/history/toview";
                case "history":
                    if (page == 1) return "/x/web-interface/history/cursor?type=archive&ps=20";
                    if (!Regex.IsMatch(cursor ?? "", @"\A[0-9]{1,16}:[1-9][0-9]{0,10}:(archive|pgc)\z")) return null;
                    string[] parts = cursor.Split(':');
                    return "/x/web-interface/history/cursor?type=archive&ps=20&max=" + parts[0] +
                        "&view_at=" + parts[1] + "&business=" + parts[2];
                case "feed":
                case "updates":
                    if (page > 1 && !Regex.IsMatch(cursor ?? "", @"\A[1-9][0-9]{0,23}\z")) return null;
                    return "/x/polymer/web-dynamic/v1/feed/all?type=" + (kind == "feed" ? "video" : "pgc") +
                        "&platform=web&timezone_offset=-480&page=" + page + (page > 1 ? "&offset=" + cursor : "");
                case "tags": return "/x/relation/tags";
                case "liveFollowing":
                    return page <= 200 ? "/x/relation/followings?vmid=" + owner + "&pn=" + page + "&ps=50&order_type=attention" : null;
                case "following": return "/x/relation/followings?vmid=" + owner + paging + "&order_type=attention";
                case "fans": return "/x/relation/followers?vmid=" + owner + paging;
                case "black": return "/x/relation/blacks?pn=" + page + "&ps=20";
                case "group":
                    return Regex.IsMatch(filter ?? "", @"\A(-10|0|[1-9][0-9]{0,9})\z") ?
                        "/x/relation/tag?tagid=" + filter + paging + "&order_type=attention" : null;
                case "card": return ValidId(id) ? "/x/web-interface/card?mid=" + id + "&photo=true" : null;
                case "stats": return ValidId(id) ? "/x/relation/stat?vmid=" + id : null;
                case "plays": return ValidId(id) ? "/x/space/upstat?mid=" + id : null;
                case "uploads":
                    if (!ValidId(id) || !Regex.IsMatch(filter ?? "", @"\A(0|[1-9][0-9]{0,7})\z")) return null;
                    return ArchivePath(id, filter, page, images, keyword, order);
                default: return null;
            }
        }
    }

    internal sealed partial class DesktopWindow
    {
        private Dictionary<string, object> biliAccount;
        private string biliImages;

        private async void ReadBiliSpace(Dictionary<string, object> data)
        {
            object value;
            if (!data.TryGetValue("request", out value) || !(value is int) || (int)value < 1) return;
            int request = (int)value;
            int page = data.TryGetValue("page", out value) && value is int ? (int)value : 0;
            var session = bili;
            string owner = BiliSpace.Field(biliAccount, "mid");
            string kind = BiliSpace.Field(data, "kind");
            int generation = statusCheck;
            if (session == null || signingOut || biliAccess != "login" || !BiliSpace.ValidId(owner))
            {
                Send(new { status = "biliSpace", request, error = "account" });
                return;
            }
            try
            {
                string id = BiliSpace.Field(data, "id");
                string path = BiliSpace.PathFor(kind, owner, id, BiliSpace.Field(data, "filter"),
                    page, BiliSpace.Field(data, "cursor"), biliImages,
                    BiliSpace.Field(data, "keyword"), BiliSpace.Field(data, "order"));
                if (path != null)
                {
                    var result = await session.Request(new { space = kind, path, page, id }, path);
                    if (closing || session != bili || generation != statusCheck || signingOut ||
                        biliAccess != "login" || BiliSpace.Field(biliAccount, "mid") != owner) return;
                    if (BiliSpace.Field(result,"access") == "guest")
                    {
                        ReportBili("guest");
                        return;
                    }
                    if (result.TryGetValue("page", out value) && value is Dictionary<string, object>)
                    {
                        Send(new { status = "biliSpace", request, page = value });
                        return;
                    }
                    Send(new { status = "biliSpace", request, error = BiliSpace.Field(result,"error") ?? "network" });
                    return;
                }
            }
            catch (Exception) { /* No account data, URLs or response text in diagnostics. */ }
            Send(new { status = "biliSpace", request, error = "unavailable" });
        }
    }
}
