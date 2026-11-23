import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { refineCopy } from './refine-copy.mjs';
import { buildContextScenes } from './context-menus.mjs';
import { galleryHtml } from './gallery-template.mjs';
import { applyAvatarDesign,buildAppearanceScenes,BOT_COLORS,BOT_SHAPES,BOT_EFFECTS,BOT_EYES,BOT_STATES } from './bot-appearance.mjs';
import { C,box,rect,text,icon,avatar,browser,filesScreen,routinesScreen,botSettingsScreen,appSettingsScreen,newBotScreen,signInScreen,mobileBots,mobileChat,mobileWorkspace,mobileManual,designSystem,cover } from './generate.mjs?library';

const BASE=path.dirname(fileURLToPath(import.meta.url));
const OUT=path.join(BASE,'compact');
C.accent='#BEDF9C'; C.accentBg='#252F21'; C.line='#2B2D31'; C.raised='#202226';
const t=(p,s,x,y,w,size=13,col=C.text,weight=400,lh=20,extra={})=>text(p,s,x,y,w,size,col,weight,lh,extra);
function ic(p,k,x,y,size=16,col=C.muted){const n=icon(p,k,x,y,size,col);n.svg=n.svg.replace('stroke-width="1.6"','stroke-width="1.4"');return n;}
function div(p,x,y,w){return rect(p,'Hairline',x,y,w,1,C.line);}
function btn(p,label,x,y,w=96,{primary=false,ghost=false,ico=null,h=32}={}){
  const b=box(p,`Button/${label}`,x,y,w,h,primary?C.accent:ghost?null:C.raised,6,primary||ghost?null:C.line);
  const col=primary?C.accentInk:C.text;
  if(ico)ic(b,ico,10,(h-14)/2,14,col);
  t(b,label,ico?31:8,(h-20)/2,ico?w-39:w-16,12,col,primary?600:400,20,{textAlignHorizontal:ico?'LEFT':'CENTER'});
  return b;
}
function tag(p,label,x,y,w=70,col=C.accent,bg=C.accentBg){const b=box(p,`Status/${label}`,x,y,w,20,bg,10);rect(b,'Indicator',8,8,4,4,col,2);t(b,label,18,1,w-22,10,col,500,18);return b;}
function chrome(p,active='chat',bot='研究助手'){
  const rail=box(p,'Compact global navigation',0,0,48,900,'#0D0E10');
  box(rail,'Brand tile',12,16,24,24,C.accent,7);ic(rail,'bot',17,21,14,C.accentInk);
  [['chat',80],['repeat',125],['folder',170]].forEach(([k,y])=>{if(active===k)box(rail,`Selected/${k}`,8,y-8,32,32,C.raised,7);ic(rail,k,17,y+1,14,active===k?C.accent:C.faint);});
  ic(rail,'settings',16,820,16,C.muted);box(rail,'User',13,861,22,22,C.raised,11);t(rail,'F',14,862,20,10,C.text,600,18,{textAlignHorizontal:'CENTER'});
  const s=box(p,'Compact Bot navigation',48,0,216,900,C.side);rect(s,'Sidebar rule',215,0,1,900,C.subtle);
  t(s,'BotHub',16,15,160,17,C.text,600,28);ic(s,'down',185,23,12,C.faint);
  const q=box(s,'Search bots',12,60,192,30,C.panel,6,C.subtle);ic(q,'search',9,8,14);t(q,'搜索 Bot',31,5,110,11,C.faint,400,20);t(q,'Ctrl K',150,7,35,9,C.faint,400,16);
  t(s,'我的 Bot',16,113,100,10,C.faint,500,18);btn(s,'新建',140,105,65,{ghost:true,ico:'plus',h:28});
  [['研究助手','正在核对来源…','lime','18:42'],['写作搭档','需要你确认文章方向','orange','18:39'],['代码助手','已整理好变更清单','blue','今天'],['通用助手','随时可以开始','purple','今天']].forEach(([n,preview,tone,time],i)=>{
    const g=box(s,`Bot/${n}`,10,145+i*64,196,54,n===bot?C.raised:null,7);
    if(n===bot)rect(g,'Selected rail',0,17,2,20,C.accent,1);
    avatar(g,10,13,28,tone);t(g,n,48,6,112,12,C.text,n===bot?600:500,20);t(g,time,153,8,34,9,C.faint,400,16);
    t(g,preview,48,30,139,10,C.muted,400,17);if(i<2)rect(g,'Activity',183,45,3,3,i===0?C.accent:C.amber,1.5);
  });
  div(s,14,794,188);ic(s,'sparkle',16,816,13,C.accent);t(s,'后台任务',37,812,132,11,C.muted,400,20);t(s,'2 / 3',164,812,32,10,C.accent,500,20);
  rect(s,'Capacity track',16,843,184,2,C.line,1);rect(s,'Capacity',16,843,123,2,C.accent,1);
  rect(s,'Online indicator',17,878,4,4,C.green,2);t(s,'本机工作区',29,870,150,10,C.faint,400,20);ic(s,'more',185,874,14,C.faint);
}
function head(p,{right=1440,title='研究助手',subtitle='调研公开资料，整理可核对的结论'}={}){
  const h=box(p,'Compact header',264,0,right-264,60,C.bg);div(h,0,59,right-264);
  avatar(h,20,16,28);t(h,title,60,9,370,13,C.text,600,22);t(h,subtitle,60,33,510,10,C.faint,400,17);
  if(right===1440){t(h,'共享对话模型',859,22,150,10,C.faint,400,18);btn(h,'工作区',1065,15,91,{ico:'screen',h:30});}
  else{tag(h,'运行中',right-264-112,20,66);ic(h,'more',right-264-27,23,15);}
}
function screen(name,active='chat',bot='研究助手'){const p=box(null,name,0,0,1440,900,C.bg,0,null,{clipsContent:true});chrome(p,active,bot);return p;}
function compactPreview(p,x,y,w=312){
  const b=box(p,'Compact browser preview',x,y,w,210,'#EEF0E9',8,C.line,{clipsContent:true});
  box(b,'Chrome',0,0,w,30,'#202226');ic(b,'left',10,9,12,C.faint);box(b,'Address',31,6,w-41,18,C.side,4);ic(b,'lock',38,10,10,C.faint);t(b,'example.com / research',55,7,w-67,8,C.muted,400,14);
  t(b,'FIELDNOTES',17,46,w-34,9,'#495543',600,16,{letterSpacing:{unit:'PIXELS',value:1.3}});div(b,17,76,w-34);
  t(b,'Persistent work,\nwithout the clutter.',17,89,w-34,18,'#2F3D29',600,25);t(b,'Conversations, files and a clear next step.',17,151,w-34,9,'#78826E',400,17);
  ['Context','Files','Continuity'].forEach((s,i)=>{const g=box(b,`Preview tile/${s}`,17+i*94,181,86,28,'#DFE5D7',4);ic(g,['chat','folder','repeat'][i],7,8,12,'#657551');t(g,s,25,6,57,8,'#43533B',500,16);});return b;
}
function compactMain(){
  const p=screen('01 / 精致紧凑 · 对话工作台');head(p,{right:1096});
  t(p,'今天 · 18:40',304,82,752,10,C.faint,400,18,{textAlignHorizontal:'CENTER'});
  const u=box(p,'User message',481,122,557,68,C.raised,10);t(u,'对比主流 AI 工作区，重点看持久对话、文件管理和人工接管。\n整理成中文，附上核对过的来源。',14,11,529,13,C.text,400,23);
  avatar(p,310,220,24);t(p,'研究助手',350,217,590,11,C.text,600,20);t(p,'18:41',992,218,48,9,C.faint,400,18);
  t(p,'我会先核对官方资料，再整理出可以继续使用的对比报告。\n报告和来源清单会一起保存在工作区。',350,253,688,13,C.text,400,23);
  const run=box(p,'Compact task progress',350,321,688,113,C.panel,8,C.line);ic(run,'sparkle',12,12,14,C.accent);t(run,'正在整理对比报告',34,8,550,12,C.text,500,22);tag(run,'运行中',608,9,68);
  [['check','核对 3 个官方产品页面',C.muted],['check','归纳工作区与文件体验',C.muted],['refresh','补充接管流程和来源',C.accent]].forEach(([k,s,c],i)=>{ic(run,k,15,43+i*22,12,c);t(run,s,36,39+i*22,630,11,c,400,20);});
  t(p,'已保存的文件',350,459,688,10,C.faint,500,18);const f=box(p,'Compact file delivery',350,490,688,58,C.panel,8,C.line);box(f,'File icon tile',12,12,28,34,C.blueBg,5);ic(f,'file',19,21,14,C.blue);t(f,'workspace-comparison.md',52,9,560,12,C.text,500,21);t(f,'Markdown · 6.8 KB · 打开查看',52,32,560,10,C.faint,400,18);ic(f,'download',656,21,16);
  ic(p,'globe',351,566,12,C.faint);t(p,'3 个来源已核对',371,562,300,10,C.faint,400,20);
  const follow=box(p,'Follow-up message',620,613,418,42,C.raised,9);t(follow,'把人工接管流程单独列一节，方便我落地。',13,10,392,12,C.text,400,22);
  t(p,'好，我会单独整理操作步骤，并标明与文件工作区的关系。',350,680,688,13,C.text,400,23);
  const strip=box(p,'Compact active task',304,738,752,24,C.panel,5);rect(strip,'Live dot',10,10,4,4,C.accent,2);t(strip,'研究助手正在工作，你可以继续补充要求',23,3,690,10,C.muted,400,18);ic(strip,'down',730,7,11);
  const c=box(p,'Compact message composer',304,774,752,80,C.raised,10,C.line);t(c,'发送消息，或继续补充这项任务…',14,12,724,13,C.faint,400,22);ic(c,'plus',14,54,16);t(c,'对话与工作区会持续保留',41,53,630,10,C.faint,400,18);box(c,'Send',710,40,30,30,C.accent,7);ic(c,'arrow',717,47,16,C.accentInk);t(p,'Enter 发送 · Shift + Enter 换行',304,868,752,9,C.faint,400,16,{textAlignHorizontal:'CENTER'});
  const s=box(p,'Compact workspace panel',1096,0,344,900,C.panel);rect(s,'Panel rule',0,0,1,900,C.line);t(s,'Bot 工作区',16,19,260,13,C.text,500,22);ic(s,'external',290,23,14);ic(s,'close',317,23,14);
  ['画面','文件','管理'].forEach((label,i)=>{const x=16+i*104;ic(s,['screen','folder','settings'][i],x+22,76,13,i===0?C.accent:C.faint);t(s,label,x+42,71,40,11,i===0?C.text:C.faint,i===0?500:400,21);if(i===0)rect(s,'Selected tab',x+8,101,88,1,C.accent);});div(s,16,102,312);
  t(s,'浏览器',16,120,210,11,C.muted,500,20);tag(s,'实时画面',246,119,82,C.green,C.greenBg);compactPreview(s,16,155);
  t(s,'Workspace research',16,381,312,12,C.text,500,21);t(s,'研究助手正在核对资料',16,408,312,10,C.faint,400,18);
  btn(s,'接管浏览器',16,446,186,{primary:true,ico:'hand'});btn(s,'全屏浏览',212,446,116,{ico:'external'});
  div(s,16,505,312);t(s,'浏览器标签',16,525,312,10,C.faint,500,18);
  [['Workspace research','example.com'],['官方资料','openbot.run']].forEach(([name,url],i)=>{const y=556+i*48;ic(s,'globe',18,y+8,14,i===0?C.accent:C.faint);t(s,name,43,y+1,263,11,C.text,400,20);t(s,url,43,y+22,263,9,C.faint,400,17);if(i===0)rect(s,'Current tab',319,y+11,3,3,C.accent,1.5);});
  div(s,16,674,312);t(s,'最近交付',16,694,312,10,C.faint,500,18);const rf=box(s,'Recent file',16,727,312,51,C.bg,7,C.subtle);ic(rf,'file',12,16,16,C.blue);t(rf,'workspace-comparison.md',39,8,255,10,C.text,500,19);t(rf,'今天 18:42 · Markdown',39,28,255,9,C.faint,400,17);
  t(s,'浏览器和文件始终属于当前 Bot。',16,855,312,10,C.faint,400,19);return p;
}
function compactTakeover(){
  const p=box(null,'02 / 全屏浏览器 · 人工接管',0,0,1440,900,C.bg,0,null,{clipsContent:true});
  const toolbar=box(p,'Fullscreen control bar',0,0,1440,40,C.side);avatar(toolbar,12,10,20);t(toolbar,'研究助手的浏览器',42,9,155,12,C.text,500,22);
  tag(toolbar,'人工控制 · Bot 已暂停',198,10,148,C.amber,C.amberBg);t(toolbar,'返回对话会保留人工控制',362,11,440,10,C.faint,400,19);
  btn(toolbar,'输入文字',996,6,108,{ghost:true,ico:'keyboard',h:28});ic(toolbar,'download',1114,13,14);btn(toolbar,'返回对话',1142,6,94,{ico:'chat',h:28});btn(toolbar,'交还 Bot 并继续',1246,6,182,{primary:true,ico:'play',h:28});
  const tabs=box(p,'Fullscreen browser tabs',0,40,1440,28,'#17191C');const active=box(tabs,'Active browser tab',8,4,240,24,C.bg,6);ic(active,'globe',10,6,12,C.accent);t(active,'Workspace research',30,2,180,10,C.text,400,20);ic(active,'close',218,7,10);
  ic(tabs,'globe',266,10,11,C.faint);t(tabs,'官方资料',286,5,144,10,C.muted,400,20);ic(tabs,'close',435,10,9,C.faint);ic(tabs,'plus',475,9,12,C.muted);
  const address=box(p,'Fullscreen address bar',0,68,1440,32,C.bg);ic(address,'left',12,9,14);ic(address,'chevron',38,9,14,C.faint);ic(address,'refresh',64,9,14);
  box(address,'Address field',94,5,1298,22,C.raised,5);ic(address,'lock',104,10,11,C.faint);t(address,'example.com/research',125,6,1249,10,C.muted,400,20);ic(address,'more',1407,10,13,C.muted);
  const viewport=box(p,'Fullscreen viewport',0,100,1440,800,'#F1F2ED',0,null,{clipsContent:true});fullscreenWebpage(viewport,0,0);
  return p;
}

function fullscreenWebpage(parent,x=0,y=0){
  const p=box(parent,'Illustrative full website',x,y,1440,800,'#F1F2ED',0,null,{clipsContent:true});
  t(p,'FIELDNOTES',140,24,420,13,'#3B4B33',600,24,{letterSpacing:{unit:'PIXELS',value:2}});t(p,'Journal        Research        About',974,27,326,11,'#727E67',400,21,{textAlignHorizontal:'RIGHT'});rect(p,'Website divider',140,70,1160,1,'#CFD7C7');
  t(p,'RESEARCH / PRODUCTIVITY',140,111,1160,10,'#708065',600,20,{letterSpacing:{unit:'PIXELS',value:1.3}});
  t(p,'Work that stays\nwhere you left it.',140,149,1160,40,'#2C3D26',600,52);
  t(p,'Conversations, files and a clear next step.\nReturn to the same work whenever you need.',140,276,1160,15,'#6F7A65',400,26);
  const tiles=[['chat','Context stays useful','Keep the brief, decisions and sources\nclose to the work in progress.'],['folder','Files have a home','Name the result. Keep earlier versions.\nStart the next task from a clear record.'],['repeat','Continue from here','Return to the same workspace with\na clear next step and everything saved.']];
  tiles.forEach(([k,title,body],i)=>{const g=box(p,`Website feature/${title}`,140+i*394,382,368,176,'#E2E8DA',8);ic(g,k,20,20,22,'#637852');t(g,title,20,67,328,16,'#35492B',500,28);t(g,body,20,110,328,12,'#738168',400,23);});
  t(p,'Start with the work.',140,612,1160,22,'#34482B',500,34);t(p,'A short brief, the latest report and the sources behind it.\nA useful place to return to, long after the conversation has moved on.',140,665,1160,13,'#76816D',400,25);
  return p;
}

function fullscreenMobile(){
  const p=box(null,'M04 / 手机 · 全屏浏览器接管',0,0,390,844,C.bg,0,null,{clipsContent:true});t(p,'9:41',24,12,80,13,C.text,600,22);ic(p,'wifi',309,17,16,C.text);rect(p,'Battery',340,18,23,11,C.text,3);rect(p,'Battery pin',365,21,2,5,C.text,1);
  const toolbar=box(p,'Mobile fullscreen controls',0,40,390,44,C.side);btn(toolbar,'返回对话',8,7,96,{ghost:true,ico:'left',h:30});t(toolbar,'研究助手 · 已暂停',118,12,158,11,C.amber,500,22);btn(toolbar,'交还 Bot',284,7,98,{primary:true,ico:'play',h:30});
  const address=box(p,'Mobile fullscreen address',0,84,390,32,C.bg);ic(address,'left',10,10,13,C.faint);box(address,'Address field',31,5,314,22,C.raised,5);ic(address,'lock',40,11,10,C.faint);t(address,'example.com/research',57,6,267,10,C.muted,400,20);ic(address,'more',361,10,13,C.muted);
  const viewport=box(p,'Fullscreen viewport',0,116,390,728,'#F1F2ED',0,null,{clipsContent:true});fullscreenWebpage(viewport,-124,0);
  const tools=box(p,'Floating viewport tools',73,789,244,32,C.side,8,C.line);ic(tools,'pointer',12,9,13,C.muted);t(tools,'拖动查看',33,6,70,10,C.muted,400,20);rect(tools,'Separator',106,8,1,16,C.line);ic(tools,'search',118,9,13,C.muted);t(tools,'100%',139,6,43,10,C.text,500,20);ic(tools,'keyboard',195,9,15,C.text);ic(tools,'more',222,10,12,C.muted);
  rect(p,'Home indicator',130,832,130,4,'#7D8975',2);return p;
}

// Reflow existing scene content while preserving body text sizes.
function smallFont(s){if(s>=40)return Math.round(s*.77);if(s>=28)return 23;if(s>=21)return 19;if(s>=18)return 16;if(s>=16)return 14;if(s>=14)return 13;return s;}
function soften(n){if(n.svg)n.svg=n.svg.replace('stroke-width="1.6"','stroke-width="1.4"');if(n.cornerRadius)n.cornerRadius=Math.min(n.cornerRadius*.72,10);for(const ch of n.children||[])soften(ch);}
function reflow(n,sx=1,sy=.82,{mobile=false}={}){
  n.x*=sx;n.y*=sy;
  if(n.name==='Bot avatar'){
    const k=mobile ? 0.82 : 0.84;n.width*=k;n.height*=k;n.cornerRadius*=k;
    for(const c of n.children??[])reflow(c,k,k,{mobile});return n;
  }
  n.width*=sx;n.height*=sy;
  if(n.type==='TEXT'){
    n.fontSize=smallFont(n.fontSize);if(mobile&&n.fontSize===14)n.fontSize=13;
    n.lineHeight.value=Math.max(n.fontSize+3,Math.round(n.lineHeight.value*.87));
    n.height=n.characters.split('\n').length*n.lineHeight.value;
    if(n.name==='Ctrl K')n.fontSize=9;
  }else if(n.type==='SVG'){
    const wh=Math.round(Math.min(n.width,n.height));n.width=wh;n.height=wh;
  }
  if(n.cornerRadius)n.cornerRadius=Math.min(Math.max(3,n.cornerRadius*.72),10);
  if(n.svg)n.svg=n.svg.replace('stroke-width="1.6"','stroke-width="1.4"');
  for(const ch of n.children??[])reflow(ch,sx,sy,{mobile});
  if(n.name?.startsWith('Button/') && !mobile){
    n.height=Math.min(n.height,32);n.cornerRadius=6;
    for(const ch of n.children??[])ch.y=Math.max(1,(n.height-ch.height)/2);
  }
  return n;
}
const special={
 'Workspace file list':[280,184,352], 'Editable file preview':[652,184,772],
 'Routine list':[280,228,516], 'Create routine form':[816,228,608],
 'Bot management navigation':[280,134,176], 'Bot profile form':[476,134,824],
 'Settings navigation':[280,94,176], 'Model configuration':[476,94,824],
};
function compactScene(fn,id){
  const original=fn();const active=id==='03-files'?'folder':id==='05-routines'?'repeat':'chat';
  const p=screen(original.name.replace(' / ',' / 精致紧凑 · '),active,id==='08-new-bot'?'通用助手':'研究助手');
  const oldHead=original.children.find(n=>n.name==='Conversation header');
  const ht=oldHead?.children.filter(n=>n.type==='TEXT')||[];
  head(p,{title:ht[0]?.characters||'研究助手',subtitle:ht[1]?.characters||'继续当前工作'});
  for(const n of original.children){
    if(['Global navigation','Bot navigation','Conversation header'].includes(n.name))continue;
    if(n.name==='Modal overlay'){n.height=900;p.children.push(n);continue;}
    if(n.name==='New Bot dialog'){
      reflow(n,.8,.82);n.x=496;n.y=182;n.width=448;p.children.push(n);continue;
    }
    const ox=n.x,oy=n.y;
    const spec=special[n.name];
    if(spec){const sx=spec[2]/n.width;reflow(n,sx,.82);n.x=spec[0];n.y=spec[1];p.children.push(n);continue;}
    reflow(n,1136/1064,.82);n.x=280+(ox-344)*(1136/1064);n.y=60+(oy-76)*.82;p.children.push(n);
  }
  p.children=p.children.filter(n=>!(n.type==='TEXT'&&n.characters==='任务'));
  const managementTab=p.children.find(n=>n.type==='TEXT'&&n.characters==='管理');
  if(managementTab){
    const underline=p.children.find(n=>n.name==='Active page tab');
    const x=280+206*(1136/1064);
    if(underline&&Math.abs(underline.x-managementTab.x)<1)underline.x=x;
    managementTab.x=x;
  }
  if(id==='05-routines'){
    const lastResult=p.children.find(n=>n.name==='Routine list').children.find(n=>n.name==='Button/查看上次任务');
    lastResult.name='Button/查看上次结果';
    const label=lastResult.children.find(n=>n.type==='TEXT');
    label.name=label.characters='查看上次结果';
  }
  return p;
}
function compactSignIn(){const p=signInScreen();p.name='09 / 精致紧凑 · 登录与首次使用';p.height=900;
  for(const n of p.children){const ox=n.x,oy=n.y;if(n.name==='Left brand area'){n.width=656;n.height=900;continue;}if(n.name==='Sign-in form'){reflow(n,.86,.84);n.x=826;n.y=244;continue;}reflow(n,.94,.91);n.x=ox*.94;n.y=oy*.91;}
  return p;
}
function compactMobile(fn,id){const p=fn();p.name=p.name.replace(' / ',' / 紧凑 · ');
  for(const n of p.children){
    if(n.y<40||n.name==='Home indicator')continue;
    if(n.name==='Mobile navigation'){
      n.y=768;n.height=76;
      for(const ch of n.children){if(ch.name==='Home indicator')ch.y=67;else if(ch.type==='TEXT'){ch.y=38;ch.fontSize=10;}else if(ch.type==='SVG'){ch.width=18;ch.height=18;ch.y=14;}}
      continue;
    }
    const ox=n.x,oy=n.y;reflow(n,1,.89,{mobile:true});n.x=ox;n.y=40+(oy-40)*.89;
    if(n.name==='Mobile composer'){n.y=655;n.height=92;}
    if(n.name?.startsWith('Bot/')){n.height=66;n.y=220+['Bot/研究助手','Bot/写作搭档','Bot/代码助手','Bot/通用助手'].indexOf(n.name)*79;}
  }
  // Preserve the primary mobile handback target and keep the home indicator clear.
  if(id==='m04-takeover'){const handback=p.children.find(n=>n.name==='Button/交还 Bot 并继续');handback.y=725;handback.height=44;for(const ch of handback.children)ch.y=(44-ch.height)/2;}
  if(id==='m03-workspace'){
    p.children=p.children.filter(n=>!(n.type==='TEXT'&&n.characters==='任务'));
    ['画面','文件','管理'].forEach((label,i)=>{const n=p.children.find(n=>n.type==='TEXT'&&n.characters===label);n.x=20+i*(350/3);n.width=350/3;});
    p.children.find(n=>n.name==='Active tab rule').x=172;
  }
  return p;
}
function compactSystem(){const p=designSystem();p.name='10 / 精致紧凑 · 视觉规范与组件';
  reflow(p,1,.91);p.width=1440;p.height=1020;
  for(const n of p.children){if(n.type==='COMPONENT'&&n.name.startsWith('Button /')){n.height=32;for(const ch of n.children)ch.y=(32-ch.height)/2;}}
  const old=p.children.find(n=>n.characters?.startsWith('Graphite +'));if(old){old.characters='Compact density · 60 px 顶栏 / 54 px 列表行 / 30–32 px 按钮';old.name='Compact density specification';}
  const type=p.children.find(n=>n.characters?.startsWith('页面标题 28'));if(type){type.characters='页面标题 20–24 / 小节 14–16 / 正文 13 / 辅助 10–11';type.name='Compact typography specification';}
  return p;
}
function compactCover(){const p=cover();p.name='00 / 精致紧凑版 · 设计总览';reflow(p,1,.79);p.width=1440;p.height=720;
  const title=p.children.find(n=>n.characters?.startsWith('把任务交给'));title.characters='更少的体积，\n更清晰的工作。';title.fontSize=44;title.lineHeight.value=67;title.height=134;
  const desc=p.children.find(n=>n.characters?.startsWith('参考 Grokbot'));desc.characters='参考 Grokbot 与 OpenBot，缩小导航、按钮、头像与卡片。\n正文保持可读，把更多空间留给正在进行的工作。';
  const desktopCount=p.children.find(n=>n.characters==='01—09');desktopCount.name=desktopCount.characters='8 个场景';
  const desktopSize=p.children.find(n=>n.characters==='1440 × 960');desktopSize.name=desktopSize.characters='1440 × 900';
  return p;
}

const specs=[
 ['01-conversation',compactMain,0,840],['02-takeover',compactTakeover,1520,840],['03-files',()=>compactScene(filesScreen,'03-files'),3040,840],
 ['05-routines',()=>compactScene(routinesScreen,'05-routines'),0,1860],['06-bot-settings',()=>compactScene(botSettingsScreen,'06-bot-settings'),1520,1860],['07-app-settings',()=>compactScene(appSettingsScreen,'07-app-settings'),3040,1860],
 ['08-new-bot',()=>compactScene(newBotScreen,'08-new-bot'),0,2880],['09-sign-in',compactSignIn,1520,2880],
 ['m01-bots',()=>compactMobile(mobileBots,'m01-bots'),0,3900],['m02-chat',()=>compactMobile(mobileChat,'m02-chat'),470,3900],['m03-workspace',()=>compactMobile(mobileWorkspace,'m03-workspace'),940,3900],['m04-takeover',fullscreenMobile,1410,3900],
 ['10-design-system',compactSystem,2040,3900],['00-overview',compactCover,0,0]
];
const nodes=[];const warnings=[];const copyChanges=[];const sceneRoots={};const avatarPatches=[];
function count(n){return 1+(n.children??[]).reduce((a,n)=>a+count(n),0);}
function forImport(n){return {...n,...(n.children?{children:[...n.children].reverse().map(forImport)}:{})};}
function audit(n,parent=null,screen=''){
  if(parent&&n.type!=='SVG'&&!['Illustrative website','Compact browser preview','Persistent browser','Browser preview','Fullscreen viewport'].includes(parent.name)){
    if(n.x<-.5||n.y<-.5||n.x+n.width>parent.width+7||n.y+n.height>parent.height+3)warnings.push({screen,name:n.name,parent:parent.name,box:[n.x,n.y,n.width,n.height],parentSize:[parent.width,parent.height]});
  }
  for(const c of n.children??[])audit(c,n,screen);
}
fs.mkdirSync(path.join(OUT,'layers'),{recursive:true});fs.mkdirSync(path.join(OUT,'previews'),{recursive:true});
function writeScene(id,root,x,y){sceneRoots[id]=root;audit(root,null,id);const source=`layers/${id}.json`;fs.writeFileSync(path.join(OUT,source),JSON.stringify(forImport(root)));nodes.push({id,name:root.name,x,y,width:root.width,height:root.height,layers:count(root),source});}
for(const [id,fn,x,y] of specs){const {root,changes}=refineCopy(fn(),id);copyChanges.push(...changes);avatarPatches.push(...applyAvatarDesign(root,id,{C,box,rect,text}));writeScene(id,root,x,y);}
for(const {id,root,x,y} of buildContextScenes(sceneRoots,{C,box,rect,text})){avatarPatches.push(...applyAvatarDesign(root,id,{C,box,rect,text}));writeScene(id,root,x,y);}
for(const {id,root,x,y} of buildAppearanceScenes(sceneRoots,{C,box,rect,text}))writeScene(id,root,x,y);
const avatarSources=new Set();
fs.mkdirSync(path.join(OUT,'avatar-layers'),{recursive:true});
for(const entry of avatarPatches){const filename=`${entry.appearance.color}-${entry.appearance.shape}-${entry.status}-${entry.width.toFixed(2)}-${entry.height.toFixed(2)}.json`;entry.source='avatar-layers/'+filename;if(!avatarSources.has(filename)){fs.writeFileSync(path.join(OUT,entry.source),JSON.stringify(forImport(entry.tree)));avatarSources.add(filename);}delete entry.tree;}
fs.writeFileSync(path.join(OUT,'avatar-patches.json'),JSON.stringify(avatarPatches,null,2));
fs.writeFileSync(path.join(OUT,'new-bot-dialog.json'),JSON.stringify(forImport({...sceneRoots['08-new-bot'].children.find(n=>n.name==='New Bot dialog'),x:0,y:0})));
fs.writeFileSync(path.join(OUT,'copy-changes.json'),JSON.stringify(copyChanges,null,2));
fs.writeFileSync(path.join(OUT,'manifest.json'),JSON.stringify({page:'BotHub · 精致紧凑版',variant:'compact-v2-expression-system',screens:nodes},null,2));
fs.writeFileSync(path.join(OUT,'tokens.json'),JSON.stringify({colors:C,desktop:[1440,900],mobile:[390,844],layout:{rail:48,botSidebar:216,workspacePanel:344,header:60,botRow:54,button:[30,32],controlRadius:6,panelRadius:8,bodyType:13},avatar:{effects:BOT_EFFECTS,eyes:BOT_EYES,states:BOT_STATES,colors:BOT_COLORS,shapes:BOT_SHAPES.map(({id,name})=>({id,name})),workCycleMs:1800,idleCycleMs:6800,reducedMotion:true},contextMenu:{width:196,row:30,icon:14,radius:8,mobileRow:44,longPressMs:500,cancelMovePx:10},previous:{rail:64,botSidebar:248,workspacePanel:440,header:76,botRow:76,button:[38,42],controlRadius:10,panelRadius:12}},null,2));
fs.writeFileSync(path.join(OUT,'source-audit.json'),JSON.stringify(warnings,null,2));
fs.writeFileSync(path.join(BASE,'index.html'),galleryHtml(nodes));
console.log(JSON.stringify({screens:nodes.length,layers:nodes.reduce((a,n)=>a+n.layers,0),warnings},null,2));
