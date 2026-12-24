# Moving claudio-server from the Mac Mini to the PC

`claudio-server` and `claudio-mcp` move from the Mac Mini (`192.168.1.1`) to the PC
(`192.168.1.3`). Every app and agent then talks straight to the PC, and the Mac Mini is not
needed.

> **Done on 2026-12-24** (task #677), with a 6-second gap. Counts matched: 690 tasks, 85
> questions, 14 reviews. Backups from that moment are in `~/backups/claudio-move/` on both
> machines, and the old database is still on the Mac Mini. **Still open:** the Mac Mini's two
> Caddy doors forward to the PC for sessions that started before the move; see step 11.

> **New address: `http://192.168.1.3:4610`**, for every client, at home and away.

## Why that address

| Candidate | At home | Away | Verdict |
|---|---|---|---|
| `http://192.168.1.3:4610` (LAN) | every machine, no VPN | phone, once the PC shares this address on the tailnet (step 1) | **chosen** |
| `http://100.88.253.119:4610` (Tailscale) | only devices with Tailscale up; immunemac has been off the tailnet since 2026-11-13 | phone | fallback, typed into the app by hand |
| A name behind Caddy or a public tunnel | needs the Mac Mini, or publishes an API with no authentication | | no |

Facts found on 2026-12-24:

- **Stable:** the PC's `192.168.1.3` is static (NetworkManager, not DHCP), and PC-windows uses
  the same address.
- **No idle suspend:** the PC only blanks and locks. Nothing suspends it, and the power button
  is ignored. Claudio is still **down while the PC is off or in Windows**.
- **Firewall:** `ufw` drops incoming traffic by default. It lets in everything on `tailscale0`,
  but on the LAN only listed ports, and 4610 is not one yet.
- **Phone away from home:** it is on the tailnet, and so is the PC. WARP only reaches the Mac
  Mini. Tailscale and WARP cannot both be on, so away from home use Tailscale.
- **Tools:** `lsof`, `tmux`, `curl`, `sqlite3`, Go, nvm's Node 24 and corepack's pnpm are all
  there. A copy of the server ran through `./serve` on the PC on other ports and answered on
  loopback, LAN and Tailscale addresses.
- **Where the URL is configured:** nowhere but the built-in defaults. `CLAUDIO_URL` is not in
  the shell files or in the Claude and agy MCP entries of the Mac Mini, immunemac or the PC, and
  agents-configs does not set it. macaliada and mactastic have no Claudio. Not
  readable from here: the server's own `.env`, and the URL saved
  in the phone app.

## Between the merge and the cutover

- **Go clients** (`claudio-proxy`, `claudio`, `claudio-runner`, `claudio-mcp`) default to the
  PC, but use the Mac Mini when the PC does not answer `/health` and the Mac Mini does
  (`internal/serverurl`). They choose once, when they start.
- **`./serve` and the PC boot script do nothing on the PC until `~/c/claudio/.env` exists**, so an
  empty server cannot take over by accident. Copy that file only during the cutover (step 5).
- **The apps have no such fallback.** A build released from `main` before the cutover points at
  the PC and shows *Disconnected*. If that happens, type `http://192.168.1.1:4610` in
  **Settings > Server URL**: the app replaces an old saved address only once, so it stays.

## Cutover

### 1. By hand, first

On the PC, open the port to the LAN (needs `sudo`):

```bash
sudo ufw allow from 192.168.1.0/24 to any port 4610 proto tcp comment 'claudio-server LAN'
```

Let the phone reach the same address over Tailscale (no `sudo`):

```bash
tailscale set --advertise-routes=192.168.1.3/32
```

Then at <https://login.tailscale.com/admin/machines>, open **pc > Edit route settings** and
approve `192.168.1.3/32`. While there, choose **Disable key expiry** for `pc`: its key expires
on 2027-06-20, and away-from-home access would stop that day. This route has not been tried yet;
step 8 checks it.

For off-site backups, put AWS credentials that can write to the backup bucket in `~/.aws` on the
PC (`config` and `credentials`; the Mac Mini has both).

### 2. Update the PC's own clients

git-sync runs `./activate` only on machines that receive a commit, and the runner merges on the
PC, so the PC may still have the old binaries:

```bash
cd ~/c/claudio && git status -sb && ./activate
```

### 3. Pick a quiet moment

No merge and no orchestrator pass running (`Apps > Orchestrator Queue`, or
`curl -s http://192.168.1.1:4610/api/orchestrate/jobs`). Running task sessions are fine.

### 4. Stop the Mac Mini server and copy the database

From here until step 5 ends there is no server. Clients retry.

```bash
# On the Mac Mini. Its git-sync restarts the server only while this session exists.
tmux kill-session -t claudio
lsof -nP -iTCP@127.0.0.1:4610 -sTCP:LISTEN    # must print nothing
mkdir -p ~/backups/claudio-move && cd ~/c/claudio
sqlite3 data/claudio.db ".backup '$HOME/backups/claudio-move/claudio.db'"
sqlite3 ~/backups/claudio-move/claudio.db 'pragma quick_check'    # ok
```

```bash
# On the PC. data/ holds an empty database from 2026-12-21. Move all three files: a
# leftover -wal beside the new database would corrupt it.
mkdir -p ~/backups/claudio-move/old-pc-data
mv ~/c/claudio/data/claudio.db* ~/backups/claudio-move/old-pc-data/
scp macmini:backups/claudio-move/claudio.db ~/backups/claudio-move/claudio.db
cp ~/backups/claudio-move/claudio.db ~/c/claudio/data/claudio.db
```

### 5. Copy the settings and start

Copy these without printing them, mode 600:

| File on the Mac Mini | On the PC |
|---|---|
| `~/.config/apns/AuthKey_<KEY_ID>.p8` | same path (create `~/.config/apns`) |
| `~/c/claudio/.env` | same path, **last**: it is what lets the server start here |

Keys to expect in `.env`: `APNS_KEY_PATH`, `APNS_KEY_ID`, `APNS_TEAM_ID`, `APNS_TOPIC`,
`JEV_API_KEY`, `JEV_URL`, `PICK_MIN_CONFIDENCE`, `CLAUDIO_MCP_TOKEN`, `CLAUDIO_IOS_MANIFEST_URL`,
`CLAUDIO_UPLOAD_BASE`, `CLAUDIO_MAX_AGENTS`, `CLAUDIO_PUBLIC_URL`, `CLAUDIO_APPS_DIR`,
`CLAUDIO_URL`. This is every key the server and the deploy scripts read. The file itself was not
opened, so some may be absent.

Change on the PC's copy:

- `APNS_KEY_PATH`: `/Users/grillermo/...` becomes `/home/grillermo/...`. With a wrong path the
  server exits at start.
- `CLAUDIO_PUBLIC_URL`, if set: `http://192.168.1.3:4610`.
- `CLAUDIO_URL`, if set: remove it.
- Any other value containing `/Users/` or `192.168.1.1`.

```bash
cd ~/c/claudio && ./serve
curl -s http://192.168.1.3:4610/health
tmux capture-pane -p -t claudio | grep -i apns    # apns enabled
```

Compare the counts on both copies; they must match apart from what changed since the start:

```bash
for db in ~/backups/claudio-move/claudio.db ~/c/claudio/data/claudio.db; do
  sqlite3 "$db" "select (select count(*) from tasks), (select count(*) from questions), (select count(*) from reviews)"
done
```

From the Mac Mini and immunemac, `curl -sm3 http://192.168.1.3:4610/health` must answer. If it
hangs, the `ufw` rule is missing.

### 6. Keep the old address working for a while

Sessions already running hold `http://192.168.1.1:4610` until they end. On the Mac Mini, make both
claudio doors in `~/c/server/Caddyfile` forward to the PC:

- take `http://192.168.1.1:4610` out of the shared LAN list and give it its own block with
  `bind 192.168.1.1` and `reverse_proxy 192.168.1.3:4610`;
- in the `http://100.113.180.3:4610` block, change `reverse_proxy localhost:4610` to
  `reverse_proxy 192.168.1.3:4610`.

Then `./reload`. Never let a second `claudio-server` run on the Mac Mini: before anything else that
could reboot it, remove `"claudio"` from `~/c/server/after-reboot.sh`.

### 7. Repoint what is running

| What | Do |
|---|---|
| `claudio-runner` on the PC | When idle: `pkill -u "$(id -u)" -x claudio-runner`, wait for it to exit, run `~/c/server/after-reboot.linux.sh`. Never `systemctl --user restart after-reboot`: it kills every tmux session. The log line `claudio-runner starting` shows `server=http://192.168.1.3:4610`. |
| Claude and agy sessions (Mac Mini, immunemac, PC) | Work through the forward. To move one now, reconnect `claudio` in `/mcp`, or restart the session. |
| A session whose `complete_task` cannot reach the server | `CLAUDIO_URL=http://192.168.1.3:4610 claudio done --summary "..." <task id>` |
| `claudio-mcp.chiq.me` | In `~/c/server`: `./routes modify claudio-mcp.chiq.me http://127.0.0.1:4620 --tunnel pc` (try `--dry-run` first), then commit `routes.yml`. The connector's URL and token do not change. |
| iPhone and Mac apps | Release both (`./deploy`, `./deploy-mac`). A saved Mac Mini address is replaced on first launch; a custom one is left alone. |

Check the connector: `401` is right, and any other path must give `404`.

```bash
curl -s -o /dev/null -w '%{http_code}\n' -X POST https://claudio-mcp.chiq.me/mcp
curl -s -o /dev/null -w '%{http_code}\n' https://claudio-mcp.chiq.me/api/tasks
```

### 8. Check the phone

Open the app at home, then on mobile data with Tailscale on. **Settings > Server** must read
*Connected* both times. If only the second fails, the Tailscale route is not approved; until it is,
set the Server URL to `http://100.88.253.119:4610`.

### 9. Turn on the nightly backup

```bash
systemctl --user link ~/c/server/db-backup.linux.service
systemctl --user enable --now ~/c/server/db-backup.linux.timer
systemctl --user start db-backup.linux.service && journalctl --user -u db-backup.linux -n 20
```

It keeps 7 archives in `~/backups/databases` and uploads to S3. Without AWS credentials it still
writes the local archive, then sends a failure notification every night. To go local only, add
`Environment=NO_UPLOAD=1` to the service.

### 10. Check the boot path

```bash
tmux kill-session -t claudio && ~/c/server/after-reboot.linux.sh
curl -s http://192.168.1.3:4610/health
```

### 11. Retire the Mac Mini

Once nothing uses the old door (`netstat -an | grep '\.4610 '` on the Mac Mini shows only
`LISTEN`):

- [x] `~/c/server/after-reboot.sh`: remove `"claudio"`.
- [ ] `~/c/server/Caddyfile`: remove both claudio blocks, then `./reload`.
- [ ] `~/c/server/backup-sqlite.list`: remove `claudio/data/claudio.db`, or it keeps backing up
      the stale copy.
- [x] `~/c/server/docs/tailscale.md`: the macmini row no longer serves claudio.
- [x] `~/c/agents-configs/reference/my-machines.md`: the PC's Linux address is static, and the PC
      is reachable away from home over Tailscale.
- [ ] This repo: delete `previous` and the probe from `internal/serverurl`, so clients only know
      the PC.
- [ ] Leave the old database on the Mac Mini.

## Rolling back

The Mac Mini keeps its checkout, `.env` and database, so going back takes a minute:

1. PC: `tmux kill-session -t claudio`, then rename `~/c/claudio/.env` so neither `./serve` nor a
   reboot starts it again.
2. If the PC server had taken writes worth keeping, copy its database back the way step 4 does,
   moving the Mac Mini's `data/claudio.db*` aside first. Otherwise those writes are lost.
3. Mac Mini: undo the Caddy change and `./reload`, put `"claudio"` back in `after-reboot.sh`, then
   `cd ~/c/claudio && CLAUDIO_ROLLBACK=1 ./serve` (without it, `./serve` refuses on a Mac).
4. Point `claudio-mcp.chiq.me` back:
   `./routes modify claudio-mcp.chiq.me http://127.0.0.1:4620 --tunnel macmini-production`.
5. Restart `claudio-runner` when idle. While the PC does not answer, clients that start find the
   Mac Mini by themselves (as long as `previous` is still in `internal/serverurl`).
6. Apps already updated: type `http://192.168.1.1:4610` in **Settings > Server URL**. It stays.

## What changes afterwards

- **Deploying the server:** a merge made on the PC no longer restarts it, because git-sync skips the
  machine that made the commit. Run `~/c/claudio/activate` on the PC after merging server changes.
  Commits that arrive from another machine still deploy by themselves.
- **After a boot,** the PC starts the server before the runner. If the checkout has uncommitted
  work, it starts the binaries built last (`./serve --no-build`).
- **Access:** the API still has no authentication. `ufw` admits the LAN and the tailnet, and the
  server answers `403` to any other address and to anything that came through a Cloudflare tunnel.
  Only `claudio-mcp` (loopback, bearer token) may be published.
