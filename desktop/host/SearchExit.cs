using System;
using System.Collections.Generic;

namespace YQDesktop
{
    internal sealed partial class DesktopWindow
    {
        // Only the host can request a shutdown. The engine freezes dispatch
        // before we ask, so a completed job cannot start its successor mid-dialog.
        private enum SearchExitStage { None, Freezing, FreezingForLive, Asking, Waiting, Failed, Finishing }
        private SearchExitStage searchExitStage;
        private int pendingSearch, searchExitTicket, searchQueued;
        private bool searchBusy, searchRunning, searchSaving, searchFailed, trayAfterSearch;
        private string searchExitCommand;
        private bool SearchClosing { get { return searchExitStage != SearchExitStage.None; } }
        private bool SearchBusy { get { return searchBusy || pendingSearch > 0 || SearchClosing; } }

        private static int SearchNumber(Dictionary<string,object> data, string field)
        {
            object n;
            return data.TryGetValue(field, out n) && n is int ? (int)n : 0;
        }

        private static bool SearchFlag(Dictionary<string,object> data, string field)
        {
            object flag;
            return data.TryGetValue(field, out flag) && object.Equals(flag, true);
        }

        private void ResetSearchExit()
        {
            pendingSearch = searchQueued = 0;
            searchBusy = searchRunning = searchSaving = searchFailed = trayAfterSearch = false;
            if (SearchClosing) Send(new { status="searchClosing", phase="closed" });
            searchExitStage = SearchExitStage.None;
            searchExitCommand = null;
        }

        private void ShowSearchExit(string phase, string message = null)
        {
            Send(new { status="searchClosing", phase, ticket=searchExitTicket, queued=searchQueued,
                running=searchRunning, saving=searchSaving, failed=searchFailed, downloads=busy, live=liveBusy, message });
        }

        private bool ProtectSearchExit()
        {
            if (!SearchBusy || engine == null || !ready) return false;
            Restore();
            if (!SearchClosing && !picking) SendSearchExit("freeze");
            return true;
        }

        private void SendSearchExit(string mode, bool liveExit = false)
        {
            int ticket = searchExitTicket == int.MaxValue ? 1 : searchExitTicket + 1;
            if (engine == null || !engine.Send(json.Serialize(new { action="searchExit", mode, ticket })))
            {
                const string retry = "引擎正忙，请稍后重试。";
                if (!SearchClosing) Note(retry);
                else ShowSearchExit(searchExitStage == SearchExitStage.Failed ? "failed" : "ask", retry);
                return;
            }
            searchExitCommand = mode;
            searchExitTicket = ticket;
            searchExitStage = mode == "freeze"
                ? (liveExit ? SearchExitStage.FreezingForLive : SearchExitStage.Freezing)
                : SearchExitStage.Waiting;
            if (mode == "confirm" || mode == "retry" || mode == "discard")
                ShowSearchExit(liveExit ? "finishing" : "saving");
        }

        private void SearchExitChoice(Dictionary<string,object> data)
        {
            if (SearchNumber(data,"ticket") != searchExitTicket) return;
            string choice = BiliSpace.Field(data,"choice");
            if (searchExitStage == SearchExitStage.Asking)
            {
                if (choice != "cancel" && choice != "tray" && choice != "confirm") return;
                trayAfterSearch = choice == "tray";
                SendSearchExit(trayAfterSearch ? "cancel" : choice);
            }
            else if (searchExitStage == SearchExitStage.Failed &&
                (choice == "stay" || choice == "retry" || choice == "discard")) SendSearchExit(choice);
        }

        private static bool ChangesSearch(string action)
        {
            return action=="searchAdd" || action=="searchPick" || action=="searchLimit" || action=="searchForget";
        }

        private void ReceiveSearch(Dictionary<string,object> data, string raw)
        {
            string reply = BiliSpace.Field(data,"reply");
            if (ChangesSearch(reply) && pendingSearch > 0) --pendingSearch;
            searchBusy = SearchFlag(data,"searchBusy");
            bool running = SearchNumber(data,"searchRunning") > 0;
            int queued = SearchNumber(data,"searchQueued");
            bool saving = SearchNumber(data,"searchSaving") > 0, failed = SearchFlag(data,"searchFailed");
            bool changed = searchRunning != running || searchQueued != queued || searchSaving != saving || searchFailed != failed;
            searchRunning = running;
            searchQueued = queued;
            searchSaving = saving;
            searchFailed = failed;
            if (reply != "searchExit")
            {
                Post(raw);
                if (changed && searchExitStage == SearchExitStage.Asking) ShowSearchExit("ask");
                return;
            }
            if (!SearchClosing || SearchNumber(data,"ticket") != searchExitTicket ||
                BiliSpace.Field(data,"mode") != searchExitCommand) return;
            switch (BiliSpace.Field(data,"phase"))
            {
                case "frozen":
                    // The user already confirmed the recordings. A search may
                    // have arrived meanwhile and still needs its own decision.
                    bool liveOnly = searchExitStage == SearchExitStage.FreezingForLive && !searchBusy && pendingSearch == 0;
                    searchExitStage = SearchExitStage.Asking;
                    if (liveOnly) SendSearchExit("confirm", true);
                    else ShowSearchExit("ask");
                    break;
                case "resumed":
                    searchExitStage = SearchExitStage.None;
                    ShowSearchExit("closed");
                    if (trayAfterSearch) HideInTray();
                    trayAfterSearch = false;
                    break;
                case "failed":
                    searchExitStage = SearchExitStage.Failed;
                    ShowSearchExit("failed", BiliSpace.Field(data,"message"));
                    break;
                case "error":
                    // A rejected exit request must never leave the modal
                    // disabled. Only offer disposal for a failed, frozen save.
                    string message = BiliSpace.Field(data,"message");
                    if (SearchFlag(data,"searchFrozen"))
                    {
                        bool afterStop=searchFailed && searchExitCommand!="freeze" && searchExitCommand!="cancel";
                        searchExitStage=afterStop ? SearchExitStage.Failed : SearchExitStage.Asking;
                        ShowSearchExit(afterStop ? "failed" : "ask",message);
                    }
                    else
                    {
                        searchExitStage=SearchExitStage.None;
                        trayAfterSearch=false;
                        ShowSearchExit("closed");
                        Note(message);
                    }
                    break;
                case "ready":
                    // At this point the engine has stopped scheduling live
                    // recordings. Final segments may still be flushing.
                    searchExitStage = SearchExitStage.Finishing;
                    liveBusy = SearchNumber(data,"running") > 0;
                    if (liveBusy) ShowSearchExit("finishing");
                    else FinishSearchExit();
                    break;
            }
        }

        private void FinishSearchExit()
        {
            if (exitConfirmed) return;
            exitConfirmed = true;
            Dispatch(Close);
        }
    }
}
