using System;
using System.Collections.Generic;
using System.Threading.Tasks;
using System.Windows.Forms;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        // Keep the same lifetime across sign-ins, tray hides and engine reconnects.
        private readonly string followRun = Guid.NewGuid().ToString("N");

        private string FollowOwner()
        {
            string owner = BiliSpace.Field(biliAccount, "mid");
            return !signingOut && bili != null && biliAccess == "login" && BiliSpace.ValidId(owner) ? owner : "";
        }

        // Identity and page responses can only originate in this account host.
        // Do not forward the account profile, login information or private paths.
        private async void SyncFollowOwner()
        {
            var sender = engine;
            string id = FollowOwner();
            string message = json.Serialize(new { action = "followAccount", id, followRun });
            while (!closing && sender != null && sender == engine && !blocked && id == FollowOwner())
            {
                if (sender.Send(message)) return;
                await Task.Delay(100);
            }
        }

        private async void ReadFollowPage(Dictionary<string, object> data)
        {
            string id = BiliSpace.Field(data, "id");
            object value;
            if (id != FollowOwner() || !BiliSpace.ValidId(id) ||
                !data.TryGetValue("page", out value) || !(value is int)) return;
            int page = (int)value;
            if (!data.TryGetValue("ticket", out value) || !(value is int)) return;
            int ticket = (int)value;
            string path = BiliSpace.PathFor("liveFollowing", id, id, "", page, "", null);
            if (path == null) return;
            var sender = engine;
            var session = bili;
            int check = statusCheck;
            Func<bool> current = () => !closing && engine == sender && session == bili &&
                check == statusCheck && id == FollowOwner();
            object result = new { error = "network" };
            try
            {
                if (page == 1)
                {
                    var identity = await session.Request(new { space = "identity" });
                    if (!current()) return;
                    if (BiliSpace.Field(identity, "access") == "guest") { ReportBili("guest"); return; }
                    if (!identity.TryGetValue("account", out value)) throw new InvalidOperationException();
                    if (BiliSpace.Field(value as Dictionary<string, object>, "mid") != id) { CheckBili(); return; }
                }
                else await Task.Delay(300);
                if (!current()) return;
                var response = await session.Request(new { space = "liveFollowing", path, page, id }, path);
                if (!current()) return;
                if (BiliSpace.Field(response, "access") == "guest") { ReportBili("guest"); return; }
                if (response.TryGetValue("page", out value) && value is Dictionary<string, object>) result = value;
            }
            catch (Exception) { /* Never log account responses. An incomplete roster must not clear any plan. */ }
            if (current() && sender != null)
                sender.Send(json.Serialize(new { action = "followPage", id, ticket, page, followPage = result }));
        }

        private void ShowFollowNotice(Dictionary<string, object> data)
        {
            if (Visible && WindowState != FormWindowState.Minimized) return;
            tray.Visible = true;
            tray.ShowBalloonTip(6000, "关注直播", BiliSpace.Field(data, "message"), ToolTipIcon.Info);
        }
    }
}
