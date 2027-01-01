"""Writes the five Loops mockups (390x844 iPhone screens) as HTML. render.sh turns them into PNGs."""
CSS = """*{box-sizing:border-box}body{margin:0;background:#F2F2F7;font-family:-apple-system,"SF Pro Text",Inter,"Noto Sans",sans-serif;color:#000;-webkit-font-smoothing:antialiased}
.p{width:390px;height:844px;position:relative;overflow:hidden}.sb{display:flex;justify-content:space-between;padding:15px 32px 0 40px;font-weight:600;font-size:16px;height:46px}
.nav{height:46px;display:flex;align-items:center;justify-content:space-between;padding:0 16px;color:#007AFF;font-size:17px}.nav b{color:#000}.nav .r{font-weight:600}
h1{font-size:30px;margin:2px 16px 8px}.h{font-size:13px;color:#6b6b70;padding:0 32px;margin:16px 0 6px}
.c{background:#fff;border-radius:12px;margin:0 16px}.r0{padding:11px 16px;border-bottom:.5px solid #d8d8dc;font-size:16px;line-height:21px}.r0:last-child{border:0}
.f{display:flex;justify-content:space-between;align-items:center;gap:12px}.s{color:#6b6b70;font-size:14px;line-height:19px}.t{font-weight:600;font-size:17px}
.sw{width:50px;height:30px;border-radius:15px;background:#34C759;position:relative;flex:none}.sw:after{content:"";position:absolute;width:26px;height:26px;border-radius:13px;background:#fff;right:2px;top:2px}
.g{display:inline-block;font-size:12px;border:1px solid #d0d0d5;border-radius:5px;padding:1px 6px;margin:6px 5px 0 0;color:#5F5F66}.gr{color:#1d7f38}.or{color:#B25E00}.re{color:#c9281e}.bl{color:#007AFF}
.tabs{position:absolute;inset:auto 0 0;height:80px;background:#F9F9FB;border-top:.5px solid #d0d0d5;display:flex;padding-top:9px;font-size:10px;color:#8E8E93;text-align:center}.tabs div{flex:1}.tabs i{display:block;font-style:normal;font-size:23px;line-height:28px}.tabs .on{color:#007AFF}
.btn{margin:12px 16px 0;background:#007AFF;color:#fff;border-radius:12px;text-align:center;padding:12px;font-weight:600;font-size:17px}"""
TABS = '<div class="tabs"><div><i>⊕</i>New Task</div><div><i>▦</i>Cards</div><div><i>✓</i>Tasks</div><div><i>◇</i>Apps</div><div class="on"><i>↻</i>Loops</div></div>'
def row(a, b="", cls=""): return f'<div class="r0 f"><span>{a}</span><span class="s {cls}">{b}</span></div>'
def page(name, body): open(name + ".html", "w").write(f'<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=390"><style>{CSS}</style><div class="p"><div class="sb"><span>9:41</span><span>5G 82%</span></div>{body}</div>')
def run(when, tags, note): return f'<div class="r0"><div class="f"><span>{when}</span><span class="s">›</span></div><div class="s">{note}</div>{tags}</div>'
g = lambda t, c="": f'<span class="g {c}">{t}</span>'

page("list", '<div class="nav"><span></span><span>＋</span></div><h1>Loops</h1><div class="c">'
 '<div class="r0"><div class="f"><span class="t">App updates</span><span class="sw"></span></div><div class="s">Every day at 9:00 · runs in server</div><div class="s">Last run today 9:00: 2 tasks created</div>' + g("Next: tomorrow 9:00") + g("1 waits for approval", "or") + '</div>'
 '<div class="r0"><div class="f"><span class="t">Sentry investigations</span><span class="sw"></span></div><div class="s">When a Sentry alert arrives · daisolar-chat</div><div class="s">Last run Dec 30, 8:33: investigation done</div>' + g("1 event waiting") + '</div></div>' + TABS)

page("detail", '<div class="nav"><span>‹ Loops</span><span>Edit</span></div><h1>App updates</h1><div class="c">' + row("On", "").replace('<span class="s "></span>', '<span class="sw"></span>') + row("Trigger", "Every day at 9:00") + row("Runs in", "server") + row("Model", "Sonnet") + row("Next run", "Tomorrow 9:00") + '</div><div class="btn">Run now</div><div class="h">Runs</div><div class="c">'
 + run("Today 9:00", g("readitsoon", "bl") + g("devin: needs approval", "or"), "31 apps checked, 2 tasks created")
 + run("Yesterday 9:00", g("No updates", "gr"), "31 apps checked, 1 skipped: task still open")
 + run("Dec 30, 9:00", g("Missed"), "The server was off. Next run was Dec 31")
 + run("Dec 29, 9:00", g("Needs review", "re"), "Session lost. Tap to open the task") + '</div>' + TABS)

page("edit", '<div class="nav"><span>Cancel</span><b>Edit loop</b><span class="r">Save</span></div><div class="h">Name</div><div class="c">' + row("App updates") + '</div><div class="h">Trigger</div><div class="c">' + row("Type", "Schedule ⌄") + row("Repeat", "Every day ⌄") + row("Time", "9:00") + '</div><div class="h">Action prompt</div><div class="c"><div class="r0 s" style="color:#000">Make sure all my applications that are exposed to the internet through a Cloudflare route are in the latest minor version, with the security fixes. Use a Haiku subagent per app to investigate. Create a task for each one that needs updating…<div style="text-align:right;color:#007AFF;font-size:13px">● Dictate</div></div></div><div class="h">Run</div><div class="c">' + row("App", "server ⌄") + row("Model", "Sonnet ⌄") + row("Model of created tasks", "Sonnet ⌄") + '</div>')

# The Statistics screens (spec section 7). Sample numbers, drawn with the app's own sections.
def seg(opts, on): return '<div style="display:flex;background:#E3E3E8;border-radius:9px;padding:2px;margin:0 16px 8px">' + "".join(f'<div style="flex:1;text-align:center;font-size:13px;padding:6px 0;border-radius:7px;{"background:#fff;font-weight:600" if o == on else ""}">{o}</div>' for o in opts) + '</div>'
def bars(days, colors, h=92):
    top = max(sum(d) for d in days)
    col = lambda d: '<div style="flex:1;display:flex;flex-direction:column;justify-content:flex-end;gap:1px">' + "".join(f'<div style="height:{v / top * h:.0f}px;background:{c}"></div>' for v, c in reversed(list(zip(d, colors))) if v) + '</div>'
    names = "".join(f'<div style="flex:1;text-align:center">{n}</div>' for n in ("Jan 9", "10", "11", "12", "13", "14", "15"))
    return f'<div style="display:flex;gap:12px;height:{h}px;border-bottom:1px solid #d0d0d5">' + "".join(map(col, days)) + f'</div><div class="s" style="display:flex;gap:12px;font-size:11px">{names}</div>'
def legend(items): return '<div class="s" style="font-size:12px;margin-top:5px">' + "".join(f'<span style="display:inline-block;width:9px;height:9px;border-radius:5px;background:{c};margin-right:5px"></span><span style="margin-right:14px">{n}</span>' for n, c in items) + '</div>'
def tiles(items): return '<div style="display:grid;grid-template-columns:1fr 1fr;gap:8px;margin:0 16px 8px">' + "".join(f'<div style="background:#fff;border-radius:10px;padding:8px 12px"><div class="t">{v}</div><div class="s" style="font-size:13px">{n}</div></div>' for v, n in items) + '</div>'
def line(name, sub, right): return f'<div class="r0 f"><div><div>{name}</div><div class="s">{sub}</div></div><div style="white-space:nowrap"><b>{right}</b> <span class="s">›</span></div></div>'
BLUE, ORANGE = "#007AFF", "#E07B00"
RANGES = ["6 h", "8 h", "7 d", "30 d", "All"]

page("stats", '<div class="nav"><span></span><b>Statistics</b><span class="r">Done</span></div>' + seg(RANGES, "7 d")
 + '<div style="margin:0 16px">' + "".join(f'<span class="g" style="background:#E3E3E8;border:0;border-radius:14px;padding:5px 10px;font-size:13px;margin-top:0">{c} ⌄</span>' for c in ("App", "Agent", "Model", "Loop")) + '</div>'
 + '<div class="s" style="text-align:center;margin:10px 0 0">Tiles and usage chart, as today</div>'
 + '<div class="h" style="margin-top:12px">Loops</div><div class="c"><div class="r0 f"><div><div class="t">3.7% of your weekly limit</div><div class="s">21.6M tokens · 9 runs</div></div></div>'
 + '<div class="r0"><div class="s" style="margin-bottom:6px">Weekly limit used per day</div>' + bars([(.28, 0), (.38, .18), (.84, 0), (.26, 0), (.52, .34), (.30, 0), (.58, 0)], (BLUE, ORANGE)) + legend([("App updates", BLUE), ("Sentry investigations", ORANGE)]) + '</div>'
 + line("App updates", "7 runs · 18.7M tokens · 0.45% per run", "3.2%") + line("Sentry investigations", "2 runs · 2.9M tokens · 0.26% per run", "0.52%") + '</div>'
 + '<div class="s" style="margin:6px 32px 0;font-size:12px;line-height:16px">Estimate. 100% is one week of all your Claude accounts. Includes the tasks each loop created, their follow-ups and planning.</div>'
 + '<div class="h">Agents</div><div class="c">' + row("Claude", "148 tasks · 190M tokens") + row("Antigravity", "31 tasks · 22M tokens") + '</div>')

page("stats-loop", '<div class="nav"><span>‹ Statistics</span><span></span></div><h1>App updates</h1><div class="s" style="margin:0 16px 8px">Last 7 days</div>'
 + tiles([("3.2%", "Of your weekly limit"), ("18.7M", "Total tokens"), ("7", "Runs"), ("0.45%", "Average per run")])
 + '<div class="h" style="margin-top:12px">Where it went</div><div class="c">' + row("Runs: finding what to do", "1.2%") + row("Tasks they created", "1.7%") + row("Follow-ups", "0.2%") + row("Planning", "0.1%") + '</div>'
 + '<div class="h">Runs</div><div class="c">'
 + line("Today 9:00", "3 tasks · 3.4M tokens", "0.58%") + line("Yesterday 9:00", "1 task · 1.1M tokens", "0.17%")
 + line("Jan 13, 9:00", "4 tasks · 3.2M tokens", "0.52%") + line("Jan 12, 9:00", "1 task · 1.0M tokens", "0.16%") + line("Jan 11, 9:00", "6 tasks · 5.0M tokens", "0.84%") + '</div>')
