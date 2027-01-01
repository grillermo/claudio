"""Writes the three Loops mockups (390x844 iPhone screens) as HTML. render.sh turns them into PNGs."""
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
