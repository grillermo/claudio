const P={hand:'M4 9V5.2a1 1 0 0 1 2 0V8V3a1 1 0 0 1 2 0v5-4a1 1 0 0 1 2 0v4.5-2.300a1 1 0 0 1 2 0V11c0 3-1.800 4.300-4 4.300S4.800 14 3.700 12L2 9.500',
bolt:'M9 1.500 3.500 9H8l-1 5.500L12.500 7H8z',glass:'M4 2h8M4 14h8M5 2c0 4 6 8 6 12M11 2c0 4-6 8-6 12',spark:'M8 2l1.500 4.500L14 8l-4.500 1.500L8 14l-1.500-4.500L2 8l4.500-1.500z',
term:'M2 3h12v10H2zM4.500 6l2 2-2 2M8.500 10h3',clock:'M8 2a6 6 0 1 0 0 12A6 6 0 0 0 8 2M8 5v3.300l2 1.200',q:'M2.500 3h11v8H8l-3 2.500V11H2.500z',line:'M3 4h10M3 8h10M3 12h6',
lock:'M4 7h8v6.500H4zM5.500 7V5a2.500 2.500 0 0 1 5 0v2',doc:'M4 1.500h5.500L12.500 5v9.500H4zM6 8h4.500M6 11h4.500',check:'M8 2a6 6 0 1 0 0 12A6 6 0 0 0 8 2M5.500 8.200l1.800 1.800 3.300-3.800',chev:'M6 3.500 10.500 8 6 12.500',down:'M3.500 6 8 10.500 12.500 6',
plug:'M6 2v3M10 2v3M4 5h8v3a4 4 0 0 1-8 0zM8 12v3',more:'M8 1.500a6.500 6.500 0 1 0 0 13 6.500 6.500 0 0 0 0-13M5 8h.01M8 8h.01M11 8h.01',filter:'M8 1.500a6.500 6.500 0 1 0 0 13 6.500 6.500 0 0 0 0-13M4.800 6.300h6.400M5.800 8.500h4.400M7 10.700h2',
plus:'M8 1.500a6.500 6.500 0 1 0 0 13 6.500 6.500 0 0 0 0-13M8 5v6M5 8h6',list:'M2 4l1 1 1.800-2M7 4h7M2 8.500l1 1 1.800-2M7 8.500h7M2 13l1 1 1.800-2M7 13h7',graph:'M8 2.200a1.600 1.600 0 1 0 0 3.200 1.600 1.600 0 0 0 0-3.200M3.500 10.600a1.600 1.600 0 1 0 0 3.200 1.600 1.600 0 0 0 0-3.200M12.500 10.600a1.600 1.600 0 1 0 0 3.200 1.600 1.600 0 0 0 0-3.200M7.200 5.300 4.300 10.700M8.800 5.300l2.900 5.400',sort:'M5 3v10M2.500 10.500 5 13l2.500-2.500M11 13V3M8.500 5.500 11 3l2.500 2.500'}
const I=(n,s)=>`<svg class="i" viewBox="0 0 16 16" ${s?`style="font-size:${s}px"`:''}><path d="${P[n]}"/></svg>`
const T=(k,i,t,m)=>({k,i,t,m})
const forced=T('orange','bolt','Forced'),need=T('orange','hand','Needs approval'),notp=T('gray','glass','Not placed yet'),being=T('purple','spark','Being placed')
const ses=n=>T('gray','term',`claude-task-${n}-claudio-task-${n}`,1),qs=n=>T('orange','q',n==1?'1 question':n+' questions'),at=t=>T('gray','clock',t),task=T('gray','check','Task'),nth=t=>T('gray','line',t)
const hold=T('gray','lock','On hold while you edit')
const LONG='Distributed test runs on every machine at home'
const row=(p,t,...g)=>({p,t,g})
const DATA={inbox:[
 {s:'Needs review',c:'red',n:1,apps:[{a:'claudio',n:1,r:[row('Orchestrator queue order','Reorder drafts waiting for placement in Queued',forced,ses(1235))]}]},
 {s:'Documents to review',c:'purple',n:1,apps:[{a:'claudio',n:1,r:[{doc:1,t:'Mint wash on deploy rows',g:[T('gray','doc','Version 2'),T('gray','q','3 comments')]}]}]},
 {s:'Waiting for your answer',c:'orange',n:1,apps:[{a:'comunidad-antesis',n:1,r:[row(LONG,'Execute plan 3: fleet core and the machine picker',qs(2),forced,ses(1210))]}]},
 {s:'Running',c:'indigo',n:2,apps:[{a:'media-server',n:1,r:[row('Tele playback','Execute plan 6: downloads',ses(1203))]},{a:'claudio',n:1,r:[row(null,'Fix the crash when a task has no title',forced,ses(1244))]}]},
 {s:'Drafts',c:'gray',n:4,apps:[{a:'claudio',n:3,r:[row('Statistics by month','Add a month picker',need),row('Statistics by month','Compare two months',need,hold),{approve:'Approve both in Statistics by month'},row(null,'Shake the phone to report a bug',notp)]},{a:'vvterm',n:1,shut:1,r:[row(null,'Keep the keyboard open when switching tabs',notp)]}]}],
queued:[
 {s:'Waiting to be placed',c:'gray',n:2,apps:[{a:'claudio',n:1,r:[row(null,'Shake the phone to report a bug',being)]},{a:'vvterm',n:1,r:[row(null,'Keep the keyboard open when switching tabs',nth('Next in line'))]}]},
 {s:'Queued',c:'blue',n:6,btn:'Reorder',apps:[{a:'one-offs',n:3,r:[row('Tinnitus notch app','Write plan 5: music preparation',nth('1st in line'),forced),row('Tinnitus notch app','Execute plan 5: music preparation',nth('2nd in line')),row('Tinnitus notch app','Deploy',nth('5th in line'))]},{a:'comunidad-antesis',n:2,r:[row(LONG,'Execute plan 4: fleet E2E',nth('3rd in line')),row(LONG,'Deploy',nth('6th in line'))]},{a:'media-server',n:1,shut:1,r:[row('Tele playback','Deploy',nth('4th in line'))]}]}],
completed:[
 {s:'Done',c:'green',n:null,apps:[{a:'claudio',n:'',fresh:2,more:'Show older',r:[row('Task row anatomy','Name the parts of a task row',task,at('4 minutes ago')),{...row('Force run','Deploy',task,at('10 minutes ago')),wash:1},{divider:1},{...row('App filter focus','Focus app filter when dropdown opens',task,at('19 minutes ago')),seen:1},{q:1,t:'Which tab should open first?',a:'Inbox',g:[T('gray','q','Question'),at('1 hour ago')]}]},{a:'comunidad-antesis',n:'',r:[row(LONG,'Execute plan 2: Rails upgrade',task,at('1 hour ago')),row(LONG,'Execute plan 1: green main',task,at('2 hours ago'))]},{a:'tubehaus',n:'',shut:1,r:[row('TubeHaus iOS install','Deploy',task,at('1 hour ago'))]}]}]}
const tag=t=>`<span class="tag k-${t.k} ${t.m?'mono':''}">${I(t.i)}<span>${t.t}</span></span>`
const tags=g=>g&&g.length?`<div class="tags">${g.map(tag).join('')}</div>`:''
const line=r=>`<div class="line">${r.p?`<span class="p">${r.p};</span> `:''}${r.t}</div>`+(r.a?`<div class="ans">${r.a}</div>`:'')
function mount(render,scrolled){
 for(const [tab,top] of [['inbox',0],['inbox',scrolled],['queued',0],['completed',0]]){
  const el=document.createElement('div');el.className='phone'
  el.innerHTML=`<div class="top"><div class="sb"><span>9:41</span><span style="font-size:13px">5G&nbsp; 82%</span></div><div class="nav">${tab=='completed'?I('filter',22):''}<span class="sp"></span><span style="color:var(--green);display:flex">${I('plug',21)}</span>${I('more',22)}</div><div class="seg">${['Inbox','Queued','Completed'].map(x=>`<div class="${x.toLowerCase()==tab?'on':''}">${x}</div>`).join('')}</div></div><div class="scroll">${render(DATA[tab],tab)}</div><div class="tabs"><div>${I('plus',25)}New Task</div><div class="on">${I('list',25)}<span class="badge">5</span>Tasks</div><div>${I('graph',25)}Apps</div></div><div class="home"></div>`
  document.body.append(el);el.querySelector('.scroll').scrollTop=top;window.after&&after(el)}}
