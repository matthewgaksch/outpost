// Copyright 2026 Matthew Gaksch. Licensed under Apache-2.0.
using System;
using System.Diagnostics;
using System.Drawing;
using System.IO;
using System.Net;
using System.Net.Http;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Web.Script.Serialization;
using System.Windows.Forms;

[assembly: AssemblyTitle("Gaksch Outpost Tray")]
[assembly: AssemblyProduct("Gaksch Outpost")]
[assembly: AssemblyCopyright("Copyright 2026 Matthew Gaksch")]

internal sealed class Tray : ApplicationContext
{
    const string Releases = "https://outpost.gaksch.net/docs/installation/#windows";
    const string Latest = "https://outpost.gaksch.net/downloads/windows.json";
    readonly string url;
    readonly string installed;
    readonly EventWaitHandle shutdown;
    readonly NotifyIcon icon = new NotifyIcon();
    readonly ContextMenuStrip menu = new ContextMenuStrip();
    readonly System.Windows.Forms.Timer timer = new System.Windows.Forms.Timer { Interval = 1000 };
    readonly HttpClient local = new HttpClient(new HttpClientHandler { UseProxy = false, AllowAutoRedirect = false }) {
        Timeout = TimeSpan.FromSeconds(3), MaxResponseContentBufferSize = 16384
    };
    readonly ToolStripMenuItem panel, docker, open, start, stop, restart, updates, download;
    bool busy, polling, checking, closing;
    DateTime nextPoll, nextUpdate;
    string notified;
    internal sealed class Health { public string status { get; set; } public bool docker_connected { get; set; } public string version { get; set; } }
    internal sealed class Release { public string tag_name { get; set; } }

    [STAThread]
    static void Main(string[] args)
    {
        int port;
        if ((args.Length != 2 && !(args.Length == 3 && args[2] == "manual")) ||
            !int.TryParse(args[0], out port) || port < 1024 || port > 65535) return;
        string path = Application.ExecutablePath.ToUpperInvariant();
        string id;
        using (var sha = SHA256.Create())
            id = BitConverter.ToString(sha.ComputeHash(Encoding.UTF8.GetBytes(path))).Replace("-", "");
        bool first;
        using (var signal = new EventWaitHandle(false, EventResetMode.ManualReset, @"Local\OutpostTray-" + id, out first)) {
            if (!first) return;
            ServicePointManager.SecurityProtocol = (SecurityProtocolType)0; // Use Windows TLS defaults.
            Application.EnableVisualStyles();
            Application.SetCompatibleTextRenderingDefault(false);
            using (var tray = new Tray(port, args[1], signal, args.Length == 2)) Application.Run(tray);
        }
    }

    ToolStripMenuItem Item(string title, Action action)
    {
        var item = new ToolStripMenuItem(title) { Enabled = action != null, Padding = new Padding(2, 4, 6, 4) };
        if (action != null) item.Click += (sender, e) => action();
        menu.Items.Add(item);
        return item;
    }

    internal Tray(int port, string version, EventWaitHandle signal, bool automatic)
    {
        url = "http://127.0.0.1:" + port;
        installed = version;
        shutdown = signal;
        menu.ShowImageMargin = false;
        menu.Font = SystemFonts.MenuFont;
        var title = Item("Gaksch Outpost   " + version, null);
        title.Font = new Font(menu.Font, FontStyle.Bold);
        panel = Item("Panel   Checking...", null);
        docker = Item("Docker   Checking...", null);
        menu.Items.Add(new ToolStripSeparator());
        open = Item("Open dashboard", () => Run("Open"));
        open.Font = new Font(menu.Font, FontStyle.Bold);
        start = Item("Start panel", () => Run("PanelStart"));
        stop = Item("Stop panel...", () => Run("Stop"));
        restart = Item("Restart panel...", () => Run("Restart"));
        start.Enabled = stop.Enabled = restart.Enabled = false;
        menu.Items.Add(new ToolStripSeparator());
        Item("Preferences...", async () => {
            if (!await Controller("Preferences") && !closing)
                MessageBox.Show("Could not open Outpost Settings. Run Setup to repair the launcher.", "Gaksch Outpost");
        });
        updates = Item("Check for updates", () => CheckUpdates(true));
        download = Item("View releases", () => {
            try { Process.Start(Releases); }
            catch (System.ComponentModel.Win32Exception) { MessageBox.Show("Open " + Releases, "Gaksch Outpost"); }
        });
        menu.Items.Add(new ToolStripSeparator());
        Item("Exit tray only", () => ExitThread());
        menu.Opening += (sender, e) => { nextPoll = DateTime.MinValue; };
        icon.ContextMenuStrip = menu;
        icon.Icon = Icon.ExtractAssociatedIcon(Application.ExecutablePath);
        icon.Text = "Gaksch Outpost - Checking panel";
        icon.DoubleClick += (sender, e) => Run("Open");
        icon.Visible = true;
        nextUpdate = DateTime.UtcNow.AddSeconds(30);
        timer.Tick += (sender, e) => {
            if (shutdown.WaitOne(0)) { ExitThread(); return; }
            if (DateTime.UtcNow >= nextPoll) Refresh();
            if (automatic && DateTime.UtcNow >= nextUpdate) CheckUpdates(false);
        };
        timer.Start();
    }

    // Fixed action names only. The installed controller checks Docker ownership and serializes changes.
    internal static async Task<bool> Controller(string action)
    {
        string script = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "outpost.ps1");
        var info = new ProcessStartInfo(Path.Combine(Environment.SystemDirectory, @"WindowsPowerShell\v1.0\powershell.exe"),
            "-NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File \"" + script + "\" -Action " + action) {
            UseShellExecute = false, CreateNoWindow = true, WorkingDirectory = Environment.SystemDirectory
        };
        return await Task.Run(() => {
            try {
                using (var proc = Process.Start(info)) {
                    if (action == "Preferences") return proc != null;
                    if (!proc.WaitForExit(action == "CheckDocker" ? 15000 : 210000)) {
                        if (action == "CheckDocker") proc.Kill();
                        return false;
                    }
                    return proc.ExitCode == 0;
                }
            } catch (Exception) { return false; }
        });
    }

    async void Refresh()
    {
        if (polling || busy || closing) return;
        polling = true;
        Health state = null;
        try {
            string json = await local.GetStringAsync(url + "/api/system/health");
            state = new JavaScriptSerializer().Deserialize<Health>(json);
        } catch (Exception) { /* A stopped panel cannot answer HTTP. Probe Docker separately. */ }
        bool online = state != null && state.status == "ok" && !String.IsNullOrEmpty(state.version);
        bool connected = online ? state.docker_connected : await Controller("CheckDocker");
        polling = false;
        if (closing || busy) return;
        nextPoll = DateTime.UtcNow.AddSeconds(online ? 10 : 30);
        panel.Text = "Panel   " + (online ? "Online" : "Offline") + "   " + url.Substring(7);
        docker.Text = "Docker   " + (connected ? "Connected" : "Unavailable");
        icon.Text = "Outpost - Panel " + (online ? "online" : "offline") + " / Docker " + (connected ? "connected" : "unavailable");
        start.Enabled = !online;
        stop.Enabled = restart.Enabled = connected;
    }

    async void Run(string action)
    {
        if (busy || closing) return;
        busy = true;
        if (action == "Stop" || action == "Restart") {
            var answer = MessageBox.Show(action + " the Outpost panel?\n\nDashboard sessions will disconnect. Game containers will keep running.",
                "Gaksch Outpost", MessageBoxButtons.YesNo, MessageBoxIcon.Question, MessageBoxDefaultButton.Button2);
            if (answer != DialogResult.Yes || closing) { busy = false; return; }
        }
        start.Enabled = stop.Enabled = restart.Enabled = open.Enabled = false;
        panel.Text = action == "Stop" ? "Stopping panel..." : action == "Restart" ? "Restarting panel..." : "Starting panel...";
        bool success = await Controller(action);
        if (closing) return;
        busy = false;
        open.Enabled = true;
        if (!success) MessageBox.Show("Could not complete the panel action. Check Docker Desktop and the Outpost container, then try again.",
            "Gaksch Outpost", MessageBoxButtons.OK, MessageBoxIcon.Warning);
        nextPoll = DateTime.MinValue;
        Refresh();
    }

    internal static bool Newer(string current, string latest)
    {
        if (String.IsNullOrEmpty(current) || String.IsNullOrEmpty(latest)) return false;
        string[] from = current.TrimStart('v').Split('+')[0].Split('-');
        string[] to = latest.TrimStart('v').Split('+')[0].Split('-');
        Version a, b;
        if (!Version.TryParse(from[0], out a) || !Version.TryParse(to[0], out b)) return false;
        if (to.Length == 1) return b > a || (b == a && from.Length > 1);
        // Only preview and RC installations receive release candidate notices.
        if (from.Length != 2 || to.Length != 2 || !to[1].StartsWith("rc.", StringComparison.Ordinal)) return false;
        int target, installed;
        if (!Int32.TryParse(to[1].Substring(3), out target) || target < 1 || b < a) return false;
        if (from[1] == "preview" || from[1].StartsWith("preview.", StringComparison.Ordinal)) return true;
        return from[1].StartsWith("rc.", StringComparison.Ordinal)
            && Int32.TryParse(from[1].Substring(3), out installed) && (b > a || target > installed);
    }

    async void CheckUpdates(bool manual)
    {
        if (checking || closing) return;
        checking = true;
        updates.Enabled = false;
        string message;
        try {
            using (var client = new HttpClient { Timeout = TimeSpan.FromSeconds(12), MaxResponseContentBufferSize = 1048576 }) {
                client.DefaultRequestHeaders.UserAgent.ParseAdd("Gaksch-Outpost-Tray");
                using (var response = await client.GetAsync(Latest)) {
                    if (response.StatusCode == HttpStatusCode.NotFound) {
                        message = "No public Windows release is available.";
                    } else {
                        response.EnsureSuccessStatusCode();
                        var release = new JavaScriptSerializer().Deserialize<Release>(await response.Content.ReadAsStringAsync());
                        var tag = release.tag_name;
                        Version parsed;
                        if (!Version.TryParse(tag.TrimStart('v').Split('-')[0], out parsed)) throw new FormatException();
                        if (Newer(installed, tag)) {
                            message = "Outpost " + tag + " is available. Select View releases to download Setup.";
                            if (!closing) {
                                download.Text = "View update " + tag;
                                if (!manual && tag != notified) {
                                    icon.ShowBalloonTip(8000, "Gaksch Outpost update", message, ToolTipIcon.Info);
                                    notified = tag;
                                }
                            }
                        } else message = "No newer stable release found. Installed version: " + installed;
                    }
                }
            }
        } catch (Exception) { message = "Could not check Outpost for updates. Try again later."; }
        if (closing) return;
        nextUpdate = DateTime.UtcNow.AddDays(1);
        checking = false;
        updates.Enabled = true;
        if (manual) MessageBox.Show(message, "Gaksch Outpost updates", MessageBoxButtons.OK, MessageBoxIcon.Information);
    }

    protected override void ExitThreadCore()
    {
        closing = true;
        timer.Stop();
        icon.Visible = false;
        icon.Dispose();
        menu.Dispose();
        local.Dispose();
        timer.Dispose();
        base.ExitThreadCore();
    }
}
