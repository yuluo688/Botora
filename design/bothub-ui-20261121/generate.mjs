import fs from 'node:fs';
import path from 'node:path';

// Native, editable layer sources for Figma MCP Bridge's html-figma importer.
// All copy and activity are illustrative; the application and its data are untouched.
const OUT = path.dirname(new URL(import.meta.url).pathname).replace(/^\/([A-Za-z]:)/, '$1');
const C = {
  bg:'#151618', side:'#111214', panel:'#1B1C1F', raised:'#232529', hover:'#2B2D31',
  line:'#303237', subtle:'#25272B', text:'#F0F1EE', muted:'#A2A6AD', faint:'#71767E',
  accent:'#C5EE8A', accentBg:'#263322', accentInk:'#172016',
  green:'#95D9AC', greenBg:'#1E3026', amber:'#F1C882', amberBg:'#352C20',
  blue:'#9EBFF5', blueBg:'#202D42', red:'#F1A5A5', redBg:'#382326', white:'#FFFFFF',
};
const rgb = h => ({r:parseInt(h.slice(1,3),16)/255,g:parseInt(h.slice(3,5),16)/255,b:parseInt(h.slice(5,7),16)/255});
const paint = (h,opacity=1) => ({type:'SOLID',color:rgb(h),opacity});
const childrenOf = p => p.children ?? (p.children=[]);
function box(p,name,x,y,w,h,fill=null,r=0,stroke=null,extra={}) {
  const n={type:'FRAME',name,x,y,width:w,height:h,fills:fill?[paint(fill)]:[],clipsContent:false,cornerRadius:r,...(stroke?{strokes:[paint(stroke)],strokeWeight:1,strokeAlign:'INSIDE'}:{}),...extra,children:[]};
  if(p) childrenOf(p).push(n); return n;
}
function rect(p,name,x,y,w,h,fill,r=0,extra={}) {
  const n={type:'RECTANGLE',name,x,y,width:w,height:h,fills:[paint(fill)],cornerRadius:r,...extra};childrenOf(p).push(n);return n;
}
function text(p,s,x,y,w,size=14,color=C.text,weight=400,line=Math.round(size*1.65),extra={}) {
  const lines=String(s).split('\n').length;
  const n={type:'TEXT',name:String(s).replace(/\n/g,' · ').slice(0,70),x,y,width:w,height:line*lines+2,
    fontFamily:/[\u3400-\u9fff]/.test(s)?'Microsoft YaHei, Noto Sans SC, Inter':'Inter, Microsoft YaHei',fontWeight:weight,fontSize:size,
    lineHeight:{unit:'PIXELS',value:line},characters:String(s),fills:[paint(color)],...extra};childrenOf(p).push(n);return n;
}
const paths={
  plus:'<path d="M12 5v14M5 12h14"/>',search:'<circle cx="10.5" cy="10.5" r="6.5"/><path d="m16 16 4.5 4.5"/>',
  chevron:'<path d="m9 5 7 7-7 7"/>',down:'<path d="m6 9 6 6 6-6"/>',left:'<path d="m14 5-7 7 7 7"/>',
  arrow:'<path d="M12 19V5m-6 6 6-6 6 6"/>',arrowRight:'<path d="M4 12h16m-6-6 6 6-6 6"/>',
  chat:'<path d="M20 11.5a7.5 7.5 0 0 1-7.5 7.5H5l-3 3V11.5A7.5 7.5 0 0 1 9.5 4h3A7.5 7.5 0 0 1 20 11.5Z"/>',
  screen:'<rect x="3" y="4" width="18" height="13" rx="2"/><path d="M8 21h8m-4-4v4"/>',
  folder:'<path d="M3 7V5a2 2 0 0 1 2-2h5l2 3h7a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z"/>',
  file:'<path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9Z"/><path d="M14 3v6h6M8 13h8m-8 4h5"/>',
  clock:'<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',check:'<path d="m5 12 4 4L19 6"/>',
  tasks:'<path d="m3 6 2 2 3-3M11 6h10M3 13l2 2 3-3m3 1h10M3 20l2 2 3-3m3 1h10"/>',
  settings:'<path d="M4 6h16M4 12h16M4 18h16"/><circle cx="9" cy="6" r="2" fill="COLOR"/><circle cx="15" cy="12" r="2" fill="COLOR"/><circle cx="9" cy="18" r="2" fill="COLOR"/>',
  more:'<circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/>',
  close:'<path d="m6 6 12 12M18 6 6 18"/>',external:'<path d="M14 3h7v7m0-7L10 14m0-9H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-5"/>',
  refresh:'<path d="M20 7v5h-5M4 17v-5h5"/><path d="M19 11a7 7 0 0 0-12-6L4 8m16 8-3 3a7 7 0 0 1-12-6"/>',
  lock:'<rect x="5" y="10" width="14" height="11" rx="2"/><path d="M8 10V7a4 4 0 0 1 8 0v3m-4 4v3"/>',
  hand:'<path d="M8 12V6a2 2 0 0 1 4 0v5-7a2 2 0 0 1 4 0v8-5a2 2 0 0 1 4 0v9c0 4-3 6-7 6h-1c-2 0-4-1-5-3l-4-6a2 2 0 0 1 3-2l2 2Z"/>',
  download:'<path d="M12 3v12m-5-5 5 5 5-5M4 16v5h16v-5"/>',upload:'<path d="M12 16V4m-5 5 5-5 5 5M4 16v5h16v-5"/>',
  repeat:'<path d="m17 2 4 4-4 4M3 11V8a2 2 0 0 1 2-2h16M7 22l-4-4 4-4m14-1v3a2 2 0 0 1-2 2H3"/>',
  bot:'<rect x="4" y="7" width="16" height="13" rx="4"/><path d="M12 3v4M1 12v4m22-4v4M9 16h6"/><circle cx="9" cy="12" r="1"/><circle cx="15" cy="12" r="1"/>',
  sparkle:'<path d="m12 2 3 7 7 3-7 3-3 7-3-7-7-3 7-3Z"/>',
  copy:'<rect x="8" y="8" width="13" height="13" rx="2"/><path d="M16 8V3H3v13h5"/>',
  pause:'<path d="M8 5v14M16 5v14"/>',play:'<path d="m8 4 12 8-12 8Z"/>',
  grid:'<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>',
  bell:'<path d="M18 8a6 6 0 0 0-12 0c0 7-3 7-3 9h18c0-2-3-2-3-9m-12 9a3 3 0 0 0 6 0"/>',
  moon:'<path d="M21 13A9 9 0 0 1 11 3 9 9 0 1 0 21 13Z"/>',
  info:'<circle cx="12" cy="12" r="9"/><path d="M12 11v6m0-10v1"/>',
  wifi:'<path d="M2 8a16 16 0 0 1 20 0M5 12a11 11 0 0 1 14 0m-11 4a5 5 0 0 1 8 0"/><circle cx="12" cy="20" r="1"/>',
  keyboard:'<rect x="2" y="5" width="20" height="14" rx="2"/><path d="M6 9h1m3 0h1m3 0h1m3 0h1M6 13h1m3 0h1m3 0h1m3 0h1M7 16h10"/>',
  pointer:'<path d="m4 3 16 9-7 2-3 7Z"/>',edit:'<path d="m15 4 5 5M4 20l5-1L21 7a2 2 0 0 0-5-5L4 14Z"/>',
  globe:'<circle cx="12" cy="12" r="9"/><ellipse cx="12" cy="12" rx="4" ry="9"/><path d="M3 12h18"/>',
};
function icon(p,k,x,y,size=18,col=C.muted){
  const svg=`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="${col}" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">${(paths[k]||paths.sparkle).replaceAll('COLOR',C.bg)}</svg>`;
  const n={type:'SVG',name:`Icon/${k}`,x,y,width:size,height:size,svg}; childrenOf(p).push(n);return n;
}
function avatar(p,x,y,size=36,tone='lime'){
  const colors={lime:[C.accent,'#293622'],blue:[C.blue,'#263348'],orange:[C.amber,'#3C3023'],purple:['#C0ACF1','#322840']};
  const [ink,bg]=colors[tone]||colors.lime;
  const a=box(p,'Bot avatar',x,y,size,size,bg,Math.round(size*.29));
  const s=size/36;
  rect(a,'Face',7*s,8*s,22*s,20*s,ink,7*s);
  rect(a,'Eye left',12*s,14*s,3*s,5*s,bg,1.5*s);rect(a,'Eye right',21*s,14*s,3*s,5*s,bg,1.5*s);
  rect(a,'Mouth',15*s,23*s,6*s,1.5*s,bg,1*s);return a;
}
function pill(p,label,x,y,color=C.green,bg=C.greenBg,w=null){
  w=w||Math.max(52,label.length*12+24);const g=box(p,`Status/${label}`,x,y,w,26,bg,13);
  rect(g,'Status dot',10,10,6,6,color,3);text(g,label,22,3,w-26,11,color,500,20);return g;
}
function button(p,label,x,y,w=110,kind='secondary',ico=null,h=38){
  const primary=kind==='primary',ghost=kind==='ghost';
  const b=box(p,`Button/${label}`,x,y,w,h,primary?C.accent:ghost?null:C.raised,10,ghost||primary?null:C.line);
  const col=primary?C.accentInk:C.text; const labelSize=13;
  if(ico) icon(b,ico,14,(h-16)/2,16,col);
  text(b,label,ico?38:8,(h-22)/2,ico?w-46:w-16,labelSize,col,primary?700:500,22,{textAlignHorizontal:ico?'LEFT':'CENTER'});
  return b;
}
function line(p,x,y,w,col=C.line){return rect(p,'Divider',x,y,w,1,col);}
function field(p,label,value,x,y,w,h=44,{multiline=false,hint=null}={}){
  text(p,label,x,y,w,12,C.muted,500,20);
  const f=box(p,`Field/${label}`,x,y+28,w,h,C.bg,9,C.line);text(f,value,14,10,w-28,13,C.text,400,24);
  if(!multiline && ['API 协议','思考程度'].includes(label)) icon(f,'down',w-28,14,14,C.faint);
  if(hint)text(p,hint,x,y+34+h,w,11,C.faint,400,19);return f;
}
function topTitle(p,k,title,sub,x=344,y=104,w=780){text(p,k,x,y,w,11,C.accent,600,18,{letterSpacing:{unit:'PIXELS',value:1.2}});text(p,title,x,y+29,w,28,C.text,700,42);if(sub)text(p,sub,x,y+82,w,13,C.muted,400,24);}
function rail(p,active='chat'){
  const r=box(p,'Global navigation',0,0,64,960,'#0D0E10');
  box(r,'Brand tile',16,20,32,32,C.accent,10);icon(r,'bot',22,26,20,C.accentInk);
  [['chat',94],['tasks',150],['repeat',206],['folder',262]].forEach(([k,y])=>{if(active===k)box(r,`Active/${k}`,12,y-8,40,40,C.raised,11);icon(r,k,23,y+3,18,active===k?C.accent:C.faint);});
  icon(r,'settings',23,850,18,C.muted);box(r,'Administrator',18,903,28,28,C.raised,14);text(r,'F',22,906,20,12,C.text,600,20,{textAlignHorizontal:'CENTER'});
}
function sidebar(p,active='研究助手',attention=false){
  const s=box(p,'Bot navigation',64,0,248,960,C.side);rect(s,'Right rule',247,0,1,960,C.subtle);
  text(s,'BotHub',22,22,120,21,C.text,700,30);icon(s,'down',202,30,15,C.faint);
  const search=box(s,'Search bots',16,78,216,38,C.panel,9,C.subtle);icon(search,'search',12,10,17);text(search,'搜索 Bot',38,8,130,12,C.faint,400,22);text(search,'Ctrl K',172,10,36,9,C.faint,400,18);
  button(s,'新建 Bot',16,128,216,'secondary','plus',38);
  text(s,'我的 Bot',22,190,120,11,C.faint,600,18);text(s,'4',205,190,18,11,C.faint,400,18);
  const bots=[['研究助手','正在核对来源…','lime','运行中'],['写作搭档','需要你确认文章方向','orange','等待人工'],['代码助手','已整理好变更清单','blue','已完成'],['通用助手','随时可以开始','purple','空闲']];
  bots.forEach(([name,preview,tone,state],i)=>{const y=224+i*86;const g=box(s,`Bot/${name}`,12,y,224,76,active===name?C.raised:null,12,active===name?C.line:null);
    if(active===name)rect(g,'Selection rail',0,23,3,28,C.accent,1);
    avatar(g,12,14,34,tone);text(g,name,58,12,123,13,C.text,600,22);text(g,i===0?'18:42':i===1?'18:39':'今天',176,14,38,10,C.faint,400,18);
    text(g,preview,58,39,155,11,C.muted,400,19);if(i<2)rect(g,'Activity',193,58,5,5,i===1?C.amber:C.accent,2.5);
  });
  const q=box(s,'Worker capacity',16,792,216,80,C.panel,12,C.subtle);icon(q,'sparkle',14,15,16,C.accent);text(q,'任务在后台继续',38,12,160,12,C.text,500,22);text(q,'2 / 3 个任务运行中',14,42,190,11,C.muted,400,20);
  rect(q,'Capacity track',14,67,188,3,C.line,1.5);rect(q,'Capacity fill',14,67,125,3,C.accent,1.5);
  line(s,16,895,216,C.subtle);rect(s,'Online',22,922,6,6,C.green,3);text(s,'本机工作区',36,912,145,11,C.muted,400,24);icon(s,'more',203,916,16,C.faint);
}
function appFrame(name,{active='chat',bot='研究助手',right=false}={}){
  const p=box(null,name,0,0,1440,960,C.bg,0,null,{clipsContent:true});rail(p,active);sidebar(p,bot);return p;
}
function header(p,{title='研究助手',sub='调研公开资料，整理可核对的结论',right=1440,mode='normal'}={}){
  const h=box(p,'Conversation header',312,0,right-312,76,C.bg);line(h,0,75,right-312,C.subtle);
  avatar(h,28,19,36,'lime');text(h,title,77,14,280,14,C.text,600,24);text(h,sub,77,40,420,11,C.muted,400,20);
  if(right>1100){text(h,'共享对话模型',right-312-380,27,150,11,C.faint,400,20);button(h,'工作区',right-312-145,19,112,'secondary','screen');}
  else icon(h,'more',right-312-43,28,20);
}
function composer(p,x=350,y=788,w=618,{running=true,compact=false}={}){
  if(running){const st=box(p,'Active task strip',x,y-42,w,32,C.panel,8);rect(st,'Live dot',12,13,6,6,C.accent,3);text(st,'研究助手正在工作，你可以继续补充要求',27,5,w-100,11,C.muted,400,21);icon(st,'down',w-26,9,14);}
  const c=box(p,'Message composer',x,y,w,118,C.raised,16,C.line);text(c,'发送消息，或继续补充这项任务…',18,16,w-36,14,C.faint,400,26);
  icon(c,'plus',16,77,20,C.muted);text(c,'对话与工作区会持续保留',48,77,w-110,10,C.faint,400,20);
  box(c,'Send',w-52,67,36,36,C.accent,11);icon(c,'arrow',w-44,75,20,C.accentInk);
  if(!compact)text(p,'Enter 发送 · Shift + Enter 换行',x+8,y+130,w-16,10,C.faint,400,18,{textAlignHorizontal:'CENTER'});
}
function browser(p,x,y,w,h,{mini=false,manual=false}={}){
  const b=box(p,mini?'Browser preview':'Persistent browser',x,y,w,h,'#EDEEE9',12,C.line,{clipsContent:true});
  const chrome=box(b,'Browser chrome',0,0,w,mini?46:82,'#202226');
  if(!mini){box(chrome,'Active tab',12,8,232,34,C.bg,8);icon(chrome,'globe',23,17,15,C.accent);text(chrome,'Workspace research',47,13,170,11,C.text,500,22);icon(chrome,'close',221,17,13);icon(chrome,'plus',266,17,15);}
  const yy=mini?13:51;icon(chrome,'left',13,yy,15,C.muted);if(!mini){icon(chrome,'chevron',43,yy,15,C.faint);icon(chrome,'refresh',73,yy,15);}
  const ax=mini?42:105;box(chrome,'Address bar',ax,yy-4,w-ax-16,24,C.bg,6);icon(chrome,'lock',ax+9,yy+1,11,C.faint);text(chrome,'example.com / research',ax+29,yy-3,w-ax-50,mini?9:11,C.muted,400,21);
  const v=box(b,'Illustrative website',0,mini?46:82,w,h-(mini?46:82),'#F1F2ED',0,null,{clipsContent:true});
  const sc=w/800;const left=mini?22:54;
  text(v,'FIELDNOTES',left,mini?20:33,w-2*left,mini?10:15,'#303B32',700,24,{letterSpacing:{unit:'PIXELS',value:2}});
  line(v,left,mini?59:79,w-2*left,'#CED4C8');text(v,'RESEARCH / 2026',left,mini?75:111,w-2*left,mini?8:10,'#708065',600,20);
  text(v,mini?'A workspace that\nkeeps the context.':'A workspace that\nkeeps the context.',left,mini?104:155,w-2*left,mini?24:48,'#243322',700,mini?34:63);
  text(v,mini?'Less searching. More work moving forward.':'Bring conversations, working files and a clear next\nstep together in one persistent place.',left,mini?182:304,w-2*left,mini?8:16,'#687261',400,mini?15:28);
  const cardY=mini?221:392;const cardH=mini?74:Math.max(104,h-cardY-140);const cw=(w-2*left-20)/3;
  ['Context','Files','Continuity'].forEach((t,i)=>{const g=box(v,`Website tile/${t}`,left+i*(cw+10),cardY,cw,cardH,'#E1E7D9',mini?5:9);icon(g,['chat','folder','repeat'][i],mini?9:18,mini?9:18,mini?14:24,'#5D7049');text(g,t,mini?9:18,mini?35:61,cw-20,mini?8:14,'#35412D',600,22);});
  return b;
}
function inspector(p,tab='画面'){
  const s=box(p,'Bot workspace panel',1000,0,440,960,C.panel);rect(s,'Left border',0,0,1,960,C.line);
  text(s,'Bot 工作区',24,22,240,14,C.text,600,24);icon(s,'external',368,27,17);icon(s,'close',401,27,17);
  ['画面','文件','任务','管理'].forEach((t,i)=>{const x=20+i*102;icon(s,['screen','folder','clock','settings'][i],x+8,81,16,t===tab?C.accent:C.faint);text(s,t,x+32,77,62,12,t===tab?C.text:C.muted,t===tab?600:400,24);if(t===tab)rect(s,'Active tab rule',x+4,112,86,2,C.accent,1);});line(s,20,114,400,C.line);return s;
}
function chatContent(p,{deliver=true,short=false}={}){
  text(p,'今天 · 18:40',350,100,618,10,C.faint,400,20,{textAlignHorizontal:'CENTER'});
  const u=box(p,'User message',430,142,538,88,C.raised,15);text(u,'对比一下主流 AI 工作区的使用体验，重点看\n持久对话、文件管理和人工接管。整理成中文。',18,14,501,14,C.text,400,27);
  avatar(p,350,263,29);text(p,'研究助手',390,262,160,12,C.text,600,22);text(p,'18:41',900,263,60,10,C.faint,400,20);
  text(p,'我会先核对官方资料，再整理成带来源的对比。\n结论和来源文件会一起留在工作区。',390,300,570,14,C.text,400,27);
  const run=box(p,'Task progress',390,379,578,150,C.panel,12,C.line);icon(run,'sparkle',16,17,17,C.accent);text(run,'正在整理对比报告',44,13,385,13,C.text,600,24);pill(run,'运行中',482,12,C.accent,C.accentBg,80);
  [['check','核对 3 个官方产品页面',C.muted],['check','归纳工作区与文件体验',C.muted],['refresh','补充接管流程和来源',C.accent]].forEach(([k,l,c],i)=>{icon(run,k,18,56+i*28,14,c);text(run,l,42,51+i*28,440,12,c,400,23);});
  if(deliver){text(p,'已保存的文件',390,554,540,11,C.muted,500,20);const d=box(p,'Delivery file',390,587,578,90,C.panel,12,C.line);box(d,'File icon tile',16,17,44,52,C.blueBg,8);icon(d,'file',27,31,22,C.blue);text(d,'workspace-comparison.md',76,17,420,13,C.text,600,24);text(d,'Markdown · 6.8 KB · 点击查看',76,48,400,11,C.muted,400,20);icon(d,'download',533,33,20,C.muted);}
  text(p,'来源已核对 · 仅展示已完成的浏览动作',390,701,570,10,C.faint,400,19);
}
function mainScreen(){
  const p=appFrame('01 / 对话工作台');header(p,{right:1000});chatContent(p);composer(p);
  const s=inspector(p);text(s,'浏览器',24,141,210,12,C.text,600,22);pill(s,'实时画面',311,138,C.green,C.greenBg,103);
  browser(s,24,180,392,332,{mini:true});text(s,'Workspace research',24,532,370,13,C.text,600,24);text(s,'研究助手正在同一个浏览器中核对资料。',24,565,390,12,C.muted,400,22);
  button(s,'接管浏览器',24,612,392,'primary','hand',42);button(s,'展开画面',24,668,392,'secondary','external',40);
  line(s,24,738,392);text(s,'最近交付',24,763,250,11,C.faint,500,20);icon(s,'file',26,802,18,C.blue);text(s,'workspace-comparison.md',57,796,305,12,C.text,500,24);icon(s,'chevron',391,802,15);
  text(s,'每个 Bot 独立保留浏览器与文件。',24,890,392,11,C.faint,400,20);return p;
}
function takeoverScreen(){
  const p=appFrame('02 / 人工接管浏览器');header(p,{title:'研究助手的浏览器',sub:'同一个页面，由你接手操作'});
  const a=box(p,'Manual control banner',336,100,1080,58,C.amberBg,12);icon(a,'hand',17,18,22,C.amber);text(a,'你正在控制浏览器 · Bot 已暂停',52,12,720,13,C.amber,600,23);text(a,'返回对话会保留人工控制，交还后 Bot 才会继续。',52,35,800,11,C.amber,400,18);pill(a,'人工控制',949,16,C.amber,'#493B27',110);
  browser(p,336,182,808,588,{manual:true});
  const r=box(p,'Control sidebar',1168,182,248,588,C.panel,12,C.line);text(r,'当前任务',20,21,208,11,C.faint,500,20);text(r,'对比 AI 工作区\n的核心使用体验',20,61,208,17,C.text,600,30);line(r,20,145,208);text(r,'需要你完成',20,168,208,12,C.amber,600,22);text(r,'检查页面内容或完成登录。\n准备好后，交还给研究助手。',20,205,208,12,C.muted,400,24);
  button(r,'返回对话',20,297,208,'secondary','chat');text(r,'保持人工控制',20,345,208,10,C.faint,400,20,{textAlignHorizontal:'CENTER'});button(r,'输入账号或密码',20,403,208,'secondary','lock');button(r,'保存截图',20,454,208,'ghost','download');text(r,'输入只发送到当前网页，\n不会存入对话。',20,521,208,10,C.faint,400,19);
  const f=box(p,'Text controls',336,792,808,58,C.panel,10,C.line);icon(f,'keyboard',18,19,20);text(f,'点选页面输入框后，在此输入文字',51,16,550,12,C.faint,400,24);button(f,'发送',710,10,84,'secondary',null,38);
  line(p,336,878,1080);button(p,'取消任务',336,899,104,'ghost');text(p,'交还后，Bot 会重新观察页面并继续原任务。',464,906,620,11,C.muted,400,22);button(p,'交还 Bot 并继续',1208,895,208,'primary','play',42);return p;
}
function pageTabs(p,active,labels=['画面','文件','任务','管理']){
  labels.forEach((l,i)=>{const x=344+i*103;text(p,l,x,96,90,13,l===active?C.text:C.faint,l===active?600:400,24);if(l===active)rect(p,'Active page tab',x,132,44,2,C.accent,1);});line(p,344,134,1064,C.subtle);
}
function filesScreen(){
  const p=appFrame('03 / 文件工作区',{active:'folder'});header(p,{title:'研究助手 · 文件工作区',sub:'文件与对话一起保留，随时回来继续'});pageTabs(p,'文件');
  text(p,'workspace',344,163,500,12,C.muted,400,22);icon(p,'chevron',424,167,14);text(p,'reports',449,163,200,12,C.text,500,22);
  button(p,'新建目录',1144,153,116,'secondary','folder');button(p,'上传文件',1272,153,136,'primary','upload');
  const list=box(p,'Workspace file list',344,218,426,602,C.panel,12,C.line);text(list,'名称',20,16,276,11,C.faint,500,20);text(list,'大小',342,16,62,11,C.faint,500,20);line(list,0,51,426);
  const rows=[['sources.txt','12.4 KB','file'],['workspace-comparison.md','6.8 KB','file'],['brief.md','2.1 KB','file'],['references','3 项','folder']];
  rows.forEach(([n,s,k],i)=>{const y=65+i*74;const g=box(list,`File row/${n}`,10,y,406,64,i===1?C.raised:null,9,i===1?C.line:null);icon(g,k,12,22,20,k==='folder'?C.amber:C.blue);text(g,n,46,11,290,12,C.text,i===1?600:400,24);text(g,i===1?'今天 18:42 · 已选择':'今天 18:40',46,36,265,10,C.faint,400,20);text(g,s,320,22,76,10,C.muted,400,20);});
  const tip=box(list,'Upload constraints',20,462,386,112,C.bg,10);icon(tip,'info',14,17,16);text(tip,'每个文件最大 8 MiB',40,12,325,11,C.text,500,22);text(tip,'支持上传文件、新建目录和保存文本副本。\n已有文件不会被覆盖。',14,49,352,11,C.muted,400,22);
  const doc=box(p,'Editable file preview',794,218,614,602,C.panel,12,C.line);icon(doc,'file',22,22,19,C.blue);text(doc,'workspace-comparison.md',54,18,390,13,C.text,600,24);icon(doc,'more',569,22,18);line(doc,0,65,614);
  text(doc,'AI 工作区体验对比',32,98,550,24,C.text,700,38);text(doc,'核对日期  2026.11.21',32,153,550,11,C.faint,400,20);text(doc,'核心结论',32,205,550,16,C.text,600,28);
  text(doc,'持久对话保存讨论过程，工作文件保存可继续使用的成果。\n两者相互补充，减少从历史消息中反复寻找资料。',32,252,550,13,C.muted,400,27);
  text(doc,'01   文件留在固定工作区',32,346,550,14,C.text,600,26);text(doc,'用明确的文件名保存报告与来源，下一次可以直接接着做。',32,389,550,12,C.muted,400,25);
  line(doc,32,464,550);button(doc,'编辑副本',32,496,144,'primary','edit');button(doc,'下载原文件',188,496,146,'secondary','download');text(doc,'编辑后另存为新文件',32,553,550,10,C.faint,400,20);
  text(p,'文件仅属于研究助手的工作区。',344,852,1064,11,C.faint,400,22);return p;
}
function tasksScreen(){
  const p=appFrame('04 / 任务历史与过程',{active:'tasks'});header(p,{title:'研究助手 · 任务',sub:'每次交办都有进度、过程和交付'});pageTabs(p,'任务');
  text(p,'任务历史',344,163,420,23,C.text,700,36);button(p,'刷新',1296,158,112,'secondary','refresh');
  ['全部','运行中','等待人工','已完成'].forEach((l,i)=>button(p,l,344+i*102,218,90,i===0?'secondary':'ghost',null,32));
  const l=box(p,'Task list',344,274,428,573,C.panel,12,C.line);
  [['对比 AI 工作区的核心体验','运行中','今天 18:40'],['整理本周产品更新摘要','已完成','今天 09:02'],['汇总竞品定价与官方链接','已完成','昨天 16:28'],['获取公开页面资料','失败','昨天 14:12']].forEach(([t,s,time],i)=>{const y=12+i*120;const g=box(l,`Task/${t}`,12,y,404,108,i===0?C.raised:null,10,i===0?C.line:null);text(g,t,16,15,370,13,C.text,600,24);pill(g,s,16,62,s==='运行中'?C.accent:s==='失败'?C.red:C.green,s==='运行中'?C.accentBg:s==='失败'?C.redBg:C.greenBg,78);text(g,time,220,66,166,10,C.faint,400,20);});button(l,'加载更早任务',16,515,396,'ghost',null,36);
  const d=box(p,'Task detail',796,218,612,629,C.panel,12,C.line);text(d,'对比 AI 工作区的核心体验',24,22,555,18,C.text,600,30);pill(d,'运行中',24,67,C.accent,C.accentBg,86);text(d,'今天 18:40 开始',128,71,430,11,C.faint,400,20);line(d,24,120,564);
  text(d,'执行过程',24,146,564,12,C.muted,500,22);rect(d,'Timeline track',35,202,1,186,C.line);
  [['18:40','收到任务，确定调研范围','check'],['18:41','已打开并核对官方资料','check'],['18:42','整理结论与来源文件','refresh']].forEach(([time,t,k],i)=>{const y=194+i*76;box(d,'Timeline marker',26,y,20,20,i===2?C.accentBg:C.greenBg,10);icon(d,k,30,y+4,12,i===2?C.accent:C.green);text(d,time,62,y-2,72,11,C.faint,400,22);text(d,t,134,y-3,438,13,i===2?C.text:C.muted,400,25);});
  line(d,24,443,564);icon(d,'file',26,475,20,C.blue);text(d,'workspace-comparison.md',59,470,440,13,C.text,500,25);text(d,'已保存到文件工作区',59,505,440,11,C.muted,400,22);button(d,'返回原对话',24,562,166,'primary','chat');button(d,'取消任务',392,562,196,'ghost',null,38);return p;
}
function routinesScreen(){
  const p=appFrame('05 / 定时例程',{active:'repeat'});header(p,{title:'研究助手 · 定时例程',sub:'让重复工作在合适的时间开始'});topTitle(p,'ROUTINES','把每天的重复工作交出去','例程触发后，会在原对话中创建任务并交付结果。',344,112,1064);
  const l=box(p,'Routine list',344,260,530,590,C.panel,12,C.line);text(l,'已保存的例程',24,21,470,13,C.text,600,24);text(l,'2 项',443,22,65,11,C.faint,400,22);
  [['每日产品简报','每天 09:00 · Asia/Shanghai','下次运行  明天 09:00',true],['晚间资料整理','每天 20:30 · Asia/Shanghai','已暂停',false]].forEach(([t,s,next,on],i)=>{const y=82+i*180;const g=box(l,`Routine/${t}`,18,y,494,155,C.bg,11,C.line);icon(g,'repeat',18,20,19,on?C.accent:C.faint);text(g,t,49,16,340,14,C.text,600,26);text(g,s,18,60,450,11,C.muted,400,22);text(g,next,18,101,340,11,on?C.green:C.faint,400,22);const sw=box(g,'Enabled toggle',435,21,40,22,on?C.accent:C.line,11);rect(sw,'Thumb',on?21:3,3,16,16,on?C.accentInk:C.faint,8);});
  button(l,'查看上次任务',24,470,186,'secondary','clock');text(l,'服务在线时按计划运行。错过的执行不会补跑。',24,536,470,11,C.faint,400,22);
  const f=box(p,'Create routine form',898,260,510,590,C.panel,12,C.line);text(f,'新建例程',24,20,452,18,C.text,600,29);icon(f,'plus',465,25,18,C.accent);
  field(f,'名称','每日产品简报',24,78,462);field(f,'要交办的事','查看指定公开来源的产品更新，\n整理为带来源链接的中文摘要。',24,174,462,104,{multiline:true});
  field(f,'每日时间','09:00',24,336,180);field(f,'时区','Asia/Shanghai',224,336,262);text(f,'下一次运行：明天 09:00',24,447,462,11,C.accent,400,22);button(f,'保存例程',24,505,462,'primary','check',42);return p;
}
function botSettingsScreen(){
  const p=appFrame('06 / Bot 资料与长期偏好');header(p,{title:'研究助手 · 管理',sub:'清晰的分工，让每次交办更合拍'});pageTabs(p,'管理');
  const nav=box(p,'Bot management navigation',344,164,214,689,C.panel,12,C.line);avatar(nav,22,24,52);text(nav,'研究助手',22,94,172,17,C.text,600,30);text(nav,'个人 Bot',22,134,172,11,C.faint,400,22);
  ['资料与分工','长期偏好','已保存的示教','定时例程'].forEach((l,i)=>{const g=box(nav,`Manage/${l}`,12,201+i*49,190,40,i===0?C.raised:null,8);icon(g,['bot','sparkle','screen','repeat'][i],12,12,16,i===0?C.accent:C.faint);text(g,l,40,8,140,12,i===0?C.text:C.muted,i===0?600:400,24);});
  text(nav,'每个 Bot 保留自己的对话、\n偏好、浏览器与文件。',20,594,178,11,C.faint,400,23);
  const f=box(p,'Bot profile form',582,164,826,689,C.panel,12,C.line);text(f,'资料与分工',28,24,760,20,C.text,600,32);field(f,'名称','研究助手',28,96,770);field(f,'分工','研究公开资料，交叉核对官方来源，\n以清晰的中文给出带出处的结论。',28,198,770,88,{multiline:true});
  line(f,28,348,770);text(f,'长期偏好',28,374,770,16,C.text,600,27);text(f,'只用于这个 Bot 的后续任务。',28,413,770,11,C.muted,400,22);
  const mem=box(f,'Preference text area',28,459,770,108,C.bg,10,C.line);text(mem,'优先使用官方来源。\n先说结论，再列依据；引用链接单独列出。',16,15,738,13,C.text,400,27);text(f,'65 / 1200',685,581,112,10,C.faint,400,20,{textAlignHorizontal:'RIGHT'});
  button(f,'保存设置',644,622,154,'primary','check');text(f,'分工描述不会改变工具权限。',28,630,550,11,C.faint,400,22);return p;
}
function appSettingsScreen(){
  const p=appFrame('07 / 应用与对话模型设置');header(p,{title:'应用设置',sub:'当前实例的通用设置'});
  const nav=box(p,'Settings navigation',344,112,212,742,C.panel,12,C.line);text(nav,'应用设置',20,20,172,14,C.text,600,26);
  ['对话模型','管理员密码','关于 BotHub'].forEach((l,i)=>{const g=box(nav,`Settings/${l}`,12,85+i*50,188,40,i===0?C.raised:null,8);icon(g,['sparkle','lock','info'][i],12,12,16,i===0?C.accent:C.faint);text(g,l,40,8,140,12,i===0?C.text:C.muted,i===0?600:400,24);});text(nav,'BotHub  1.0.0-dev\n本机工作区',20,659,172,11,C.faint,400,24);
  const f=box(p,'Model configuration',580,112,828,742,C.panel,12,C.line);text(f,'对话模型',28,22,765,21,C.text,600,34);text(f,'所有 Bot 共用此模型。保存后，新领取的任务会使用新配置。',28,74,765,12,C.muted,400,23);
  text(f,'启用对话模型',28,124,600,13,C.text,500,25);const sw=box(f,'Model enabled',755,124,44,24,C.accent,12);rect(sw,'Thumb',24,4,16,16,C.accentInk,8);line(f,28,177,772);
  field(f,'API 协议','OpenAI Responses',28,202,772);field(f,'API 地址','https://api.example.com/v1',28,299,772);field(f,'当前模型','服务商提供的模型 ID',28,396,370);field(f,'思考程度','服务商默认',422,396,378);
  text(f,'API Key',28,492,772,12,C.muted,500,20);const key=box(f,'Secret input',28,522,772,44,C.bg,9,C.line);text(key,'已有密钥 · 留空以保留',14,10,730,13,C.faint,400,24);icon(key,'lock',735,14,16,C.faint);
  text(f,'更多模型选项',28,593,744,12,C.text,500,24);icon(f,'down',777,598,15);line(f,28,640,772);text(f,'保存后的密钥不会回显。',28,680,530,11,C.faint,400,22);button(f,'保存应用设置',600,670,200,'primary','check',42);return p;
}
function newBotScreen(){
  const p=appFrame('08 / 新建 Bot 与空对话');header(p,{title:'通用助手',sub:'你的下一项工作，从一句话开始'});
  avatar(p,836,247,72,'purple');text(p,'今天，一起完成什么？',632,359,472,31,C.text,700,48,{textAlignHorizontal:'CENTER'});text(p,'把目标交给 Bot，随时查看画面、补充要求或接手。',560,434,616,14,C.muted,400,27,{textAlignHorizontal:'CENTER'});
  ['调研一份公开资料','整理工作区文件','帮我比较几个方案'].forEach((l,i)=>button(p,l,602+i*178,510,166,'secondary',null,42));composer(p,454,740,844,{running:false});
  const overlay=rect(p,'Modal overlay',0,0,1440,960,'#000000',0,{opacity:.56});
  const m=box(p,'New Bot dialog',470,198,560,568,C.panel,18,C.line);text(m,'新建 Bot',28,24,475,23,C.text,600,36);icon(m,'close',512,33,19);text(m,'给它一个名字和清晰的分工。',28,78,504,12,C.muted,400,24);
  avatar(m,28,126,48,'blue');text(m,'每个 Bot 有独立的对话与工作区',94,133,410,12,C.muted,400,24);field(m,'名称','例如：研究助手',28,212,504);field(m,'分工','描述你希望它负责的工作…',28,313,504,86,{multiline:true});text(m,'分工会提供给模型，请勿填写密码或密钥。',28,447,504,11,C.faint,400,22);button(m,'创建 Bot',368,500,164,'primary','plus',42);button(m,'取消',270,500,84,'ghost',null,42);return p;
}
function signInScreen(){
  const p=box(null,'09 / 登录与首次使用',0,0,1440,960,C.bg,0,null,{clipsContent:true});
  box(p,'Left brand area',0,0,688,960,C.side);avatar(p,64,64,44);text(p,'BotHub',124,68,300,23,C.text,700,36);text(p,'你的 Bot，\n始终有处可继续。',64,298,562,47,C.text,700,76);text(p,'对话 · 浏览器 · 文件\n一项任务，从交办到交付。',66,514,558,17,C.muted,400,33);
  const visual=box(p,'Workspace illustration',65,679,558,129,C.panel,14,C.line);avatar(visual,23,24,36);text(visual,'研究助手',76,22,370,13,C.text,600,25);text(visual,'对比报告已整理好，文件留在工作区。',76,63,440,13,C.muted,400,25);icon(visual,'check',502,37,20,C.accent);
  text(p,'自托管 · 单管理员工作区',64,885,560,11,C.faint,400,22);
  const f=box(p,'Sign-in form',824,247,448,496);text(f,'欢迎回来',0,0,448,30,C.text,700,46);text(f,'登录后，继续和你的 Bot 一起工作。',0,68,448,14,C.muted,400,26);
  text(f,'管理员密码',0,149,448,12,C.muted,500,22);const inp=box(f,'Password field',0,184,448,52,C.panel,10,C.line);text(inp,'输入管理员密码',16,14,416,14,C.faint,400,25);button(f,'登录 BotHub',0,265,448,'primary','arrowRight',48);
  const notice=box(f,'Setup variant note',0,357,448,109,C.panel,10,C.subtle);icon(notice,'lock',16,18,17,C.muted);text(notice,'首次启动时',45,13,380,12,C.text,600,24);text(notice,'在此设置并确认管理员密码，\n随后配置对话模型即可开始。',16,51,416,12,C.muted,400,25);return p;
}
function mobileFrame(name){const p=box(null,name,0,0,390,844,C.bg,0,null,{clipsContent:true});text(p,'9:41',24,13,90,13,C.text,600,22);icon(p,'wifi',309,17,16,C.text);rect(p,'Battery',340,18,23,11,C.text,3);rect(p,'Battery pin',365,21,2,5,C.text,1);return p;}
function mobileBottom(p,active='对话'){
  const b=box(p,'Mobile navigation',0,758,390,86,C.side);line(b,0,0,390,C.line);['Bot','对话','工作区'].forEach((s,i)=>{const x=36+i*128;icon(b,['bot','chat','screen'][i],x+17,14,21,s===active?C.accent:C.faint);text(b,s,x,41,58,10,s===active?C.accent:C.faint,s===active?600:400,18,{textAlignHorizontal:'CENTER'});});rect(b,'Home indicator',130,77,130,4,C.muted,2);return b;
}
function mobileBots(){
  const p=mobileFrame('M01 / 手机 · Bot 列表');text(p,'BotHub',20,61,230,25,C.text,700,37);icon(p,'settings',346,70,22);const s=box(p,'Search',20,122,350,44,C.panel,12,C.line);icon(s,'search',14,13,18);text(s,'搜索 Bot',44,10,285,13,C.faint,400,24);
  text(p,'我的 Bot',20,197,280,12,C.muted,500,22);button(p,'新建',282,189,88,'secondary','plus',34);
  [['研究助手','正在核对官方来源…','lime','18:42'],['写作搭档','需要你确认文章方向','orange','18:39'],['代码助手','已整理好变更清单','blue','今天'],['通用助手','随时可以开始','purple','今天']].forEach(([n,t,c,time],i)=>{const g=box(p,`Bot/${n}`,12,238+i*98,366,88,i===0?C.panel:null,12,i===0?C.line:null);avatar(g,12,18,44,c);text(g,n,70,14,220,14,C.text,600,26);text(g,t,70,48,273,12,C.muted,400,24);text(g,time,302,19,52,10,C.faint,400,20);if(i===1)rect(g,'Unread dot',330,58,6,6,C.amber,3);});
  pill(p,'2 个任务运行中',20,684,C.accent,C.accentBg,150);mobileBottom(p,'Bot');return p;
}
function mobileChat(){
  const p=mobileFrame('M02 / 手机 · 任务对话');icon(p,'left',18,69,21);avatar(p,53,58,36);text(p,'研究助手',103,55,220,14,C.text,600,25);text(p,'正在整理报告',103,83,220,10,C.accent,400,20);icon(p,'screen',347,69,22);line(p,0,113,390,C.subtle);
  const u=box(p,'User message',66,145,304,85,C.raised,14);text(u,'对比主流 AI 工作区，重点看文件\n管理和人工接管，整理成中文。',14,13,276,13,C.text,400,26);
  avatar(p,20,263,28);text(p,'研究助手',60,263,280,11,C.text,600,22);text(p,'官方资料已核对完。我正在整理报告，\n完成的文件会一起留在工作区。',60,303,310,13,C.text,400,26);
  const g=box(p,'Task progress',60,386,310,141,C.panel,12,C.line);icon(g,'sparkle',14,17,17,C.accent);text(g,'正在整理报告',41,13,252,12,C.text,600,24);line(g,14,53,282,C.subtle);icon(g,'check',15,71,14,C.green);text(g,'核对官方资料',38,66,252,11,C.muted,400,22);icon(g,'refresh',15,106,14,C.accent);text(g,'补充接管流程与来源',38,101,252,11,C.accent,400,22);
  const c=box(p,'Mobile composer',16,616,358,117,C.raised,15,C.line);text(c,'继续补充要求…',15,14,325,13,C.faint,400,25);icon(c,'plus',15,78,20);text(c,'Bot 正在工作',46,78,230,10,C.muted,400,20);box(c,'Send',310,68,34,34,C.accent,10);icon(c,'arrow',317,75,20,C.accentInk);mobileBottom(p,'对话');return p;
}
function mobileWorkspace(){
  const p=mobileFrame('M03 / 手机 · 工作区与文件');icon(p,'left',18,70,20);text(p,'研究助手的工作区',55,61,295,17,C.text,600,30);icon(p,'more',350,70,20);
  ['画面','文件','任务','管理'].forEach((l,i)=>{text(p,l,20+i*94,123,70,13,i===1?C.text:C.faint,i===1?600:400,24,{textAlignHorizontal:'CENTER'});if(i===1)rect(p,'Active tab rule',126,159,46,2,C.accent,1);});line(p,20,161,350,C.line);
  text(p,'workspace / reports',20,185,350,11,C.muted,400,22);button(p,'上传文件',20,232,168,'primary','upload',40);button(p,'新建目录',202,232,168,'secondary','folder',40);
  [['workspace-comparison.md','Markdown · 6.8 KB'],['sources.txt','文本 · 12.4 KB'],['brief.md','Markdown · 2.1 KB']].forEach(([t,s],i)=>{const g=box(p,`File/${t}`,20,298+i*99,350,84,C.panel,12,C.line);box(g,'File icon',13,17,38,48,C.blueBg,8);icon(g,'file',22,29,20,C.blue);text(g,t,65,15,267,12,C.text,500,24);text(g,s,65,47,243,10,C.muted,400,20);});
  const tip=box(p,'Workspace note',20,630,350,82,C.accentBg,12);icon(tip,'info',14,17,17,C.accent);text(tip,'文件会保留在当前 Bot 的工作区',41,12,292,11,C.accent,500,23);text(tip,'下次可以从同一份资料继续。',14,45,322,11,C.muted,400,22);mobileBottom(p,'工作区');return p;
}
function mobileManual(){
  const p=mobileFrame('M04 / 手机 · 浏览器接管');icon(p,'left',18,69,20);text(p,'浏览器接管',54,61,260,17,C.text,600,30);icon(p,'more',348,69,20);
  const a=box(p,'Manual banner',16,116,358,70,C.amberBg,12);icon(a,'hand',14,16,18,C.amber);text(a,'由你控制 · Bot 已暂停',43,11,297,12,C.amber,600,24);text(a,'返回对话仍会保留人工控制。',14,42,330,11,C.amber,400,21);
  browser(p,16,205,358,307,{mini:true,manual:true});text(p,'画面可缩放，点选后输入文字',16,531,358,11,C.muted,400,22,{textAlignHorizontal:'CENTER'});
  const f=box(p,'Remote typing',16,578,358,48,C.panel,10,C.line);icon(f,'keyboard',13,15,18);text(f,'点选输入框后输入…',43,13,235,12,C.faint,400,23);button(f,'发送',283,7,66,'secondary',null,34);
  button(p,'返回对话',16,650,172,'secondary','chat',42);button(p,'输入账号或密码',202,650,172,'secondary','lock',42);button(p,'交还 Bot 并继续',16,722,358,'primary','play',48);text(p,'交还后，Bot 会重新观察页面并继续。',16,785,358,10,C.faint,400,20,{textAlignHorizontal:'CENTER'});rect(p,'Home indicator',130,830,130,4,C.muted,2);return p;
}
function designSystem(){
  const p=box(null,'10 / 视觉规范与组件',0,0,1440,1120,C.bg);text(p,'BOT HUB / DESIGN SYSTEM',48,36,1344,11,C.accent,600,20,{letterSpacing:{unit:'PIXELS',value:2}});text(p,'一套安静、明确的工作界面',48,88,1344,34,C.text,700,52);text(p,'Graphite + Signal Lime · 中文优先 · 8 px 间距体系',48,157,1344,14,C.muted,400,26);line(p,48,217,1344);
  text(p,'01   颜色',48,247,1344,15,C.text,600,26);const swatches=[['Canvas',C.bg],['Sidebar',C.side],['Surface',C.panel],['Raised',C.raised],['Border',C.line],['Primary',C.accent],['Human',C.amber],['Success',C.green]];
  swatches.forEach(([l,c],i)=>{const x=48+i*170;box(p,`Token/${l}`,x,295,152,64,c,9,i<5?C.line:null);text(p,l,x,372,152,12,C.text,500,22);text(p,c.toUpperCase(),x,400,152,11,C.faint,400,20);});
  line(p,48,452,1344);text(p,'02   字号与节奏',48,481,630,15,C.text,600,26);text(p,'把复杂留给 Bot',48,531,620,30,C.text,700,48);text(p,'页面标题 28–32 / 重点信息 18 / 正文 14 / 辅助 11–12',48,598,630,12,C.muted,400,24);text(p,'中文 Microsoft YaHei · 英文 Inter · 正文行高 1.7',48,637,630,12,C.faint,400,24);
  text(p,'03   可编辑的原生组件',760,481,632,15,C.text,600,26);
  const b1=button(p,'主要操作',760,536,174,'primary','arrowRight',42);b1.type='COMPONENT';b1.name='Button / Primary';
  const b2=button(p,'次要操作',950,536,174,'secondary','folder',42);b2.type='COMPONENT';b2.name='Button / Secondary';
  const b3=button(p,'轻量操作',1140,536,174,'ghost','more',42);b3.type='COMPONENT';b3.name='Button / Ghost';
  [['运行中',C.accent,C.accentBg],['等待人工',C.amber,C.amberBg],['已完成',C.green,C.greenBg],['失败',C.red,C.redBg],['排队中',C.muted,C.raised],['已暂停',C.amber,C.amberBg]].forEach(([l,c,b],i)=>{const q=pill(p,l,760+(i%3)*190,613+Math.floor(i/3)*46,c,b,154);q.type='COMPONENT';q.name=`Status / ${l}`;});
  line(p,48,750,1344);text(p,'04   图标、头像与输入',48,781,1344,15,C.text,600,26);['chat','screen','folder','clock','repeat','settings','hand','download','search','sparkle'].forEach((k,i)=>icon(p,k,48+i*57,833,22,C.muted));['lime','blue','orange','purple'].forEach((c,i)=>avatar(p,760+i*65,824,44,c));
  const c=box(p,'Input / Message',48,898,620,142,C.raised,14,C.line);c.type='COMPONENT';text(c,'发送消息或补充要求…',18,16,584,14,C.faint,400,26);icon(c,'plus',18,99,20);button(c,'发送',510,90,92,'primary','arrow',36);
  const note=box(p,'Interaction rules',760,898,632,142,C.panel,14,C.line);text(note,'状态同时使用文字、图标和颜色',20,18,592,13,C.text,600,25);text(note,'接管与审批分开；返回对话不隐式交还。\n任务在后台继续；文件与对话保持同一 Bot 归属。',20,60,592,12,C.muted,400,25);return p;
}
function cover(){
  const p=box(null,'00 / 设计总览',0,0,1440,900,'#101213',0,null,{clipsContent:true});
  avatar(p,60,53,42);text(p,'BotHub',116,55,400,24,C.text,700,36);text(p,'WORKSPACE REDESIGN / 2026.11',960,63,420,11,C.muted,500,22,{textAlignHorizontal:'RIGHT',letterSpacing:{unit:'PIXELS',value:1.6}});
  text(p,'把任务交给 Bot，\n把注意力留给自己。',60,195,1220,62,C.text,700,91);text(p,'参考 Grokbot 的对话与接管流程，以及 OpenBot 的持久工作区。\n为 BotHub 现有功能设计的中文深色界面。',65,432,1120,18,C.muted,400,34);
  const items=[['01—09','桌面核心场景','1440 × 960'],['M01—M04','手机关键流程','390 × 844'],['SYSTEM','视觉规范与组件','文字、图标、状态、输入']];
  items.forEach(([k,t,s],i)=>{const x=60+i*450;line(p,x,607,420);text(p,k,x,635,420,11,C.accent,600,22,{letterSpacing:{unit:'PIXELS',value:1.3}});text(p,t,x,682,420,22,C.text,600,36);text(p,s,x,735,420,13,C.muted,400,24);});
  text(p,'示例任务与内容用于设计展示。布局对应现有能力；不代表新增多人、频道或平台连接器。',60,829,1320,11,C.faint,400,22);return p;
}

const screens=[
 ['00-overview',cover,0,0],
 ['01-conversation',mainScreen,0,1040],['02-takeover',takeoverScreen,1520,1040],['03-files',filesScreen,3040,1040],
 ['04-tasks',tasksScreen,0,2120],['05-routines',routinesScreen,1520,2120],['06-bot-settings',botSettingsScreen,3040,2120],
 ['07-app-settings',appSettingsScreen,0,3200],['08-new-bot',newBotScreen,1520,3200],['09-sign-in',signInScreen,3040,3200],
 ['m01-bots',mobileBots,0,4300],['m02-chat',mobileChat,470,4300],['m03-workspace',mobileWorkspace,940,4300],['m04-takeover',mobileManual,1410,4300],
 ['10-design-system',designSystem,2040,4300]
];
if (!new URL(import.meta.url).searchParams.has('library')) {
const manifest=[];
function reverseForImporter(n){const v={...n};if(n.children)v.children=[...n.children].reverse().map(reverseForImporter);return v;}
function count(n){return 1+(n.children??[]).reduce((sum,c)=>sum+count(c),0);}
function esc(s){return String(s).replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;').replaceAll('"','&quot;');}
function col(p){if(!p?.color)return 'none';const {r,g,b}=p.color;return `rgb(${Math.round(r*255)},${Math.round(g*255)},${Math.round(b*255)})`;}
function renderSVG(n){
  const fill=col(n.fills?.[0]);const stroke=col(n.strokes?.[0]);
  if(n.type==='SVG')return n.svg.replace('<svg ',`<svg x="${n.x}" y="${n.y}" `).replace('width="24"',`width="${n.width}"`).replace('height="24"',`height="${n.height}"`);
  if(n.type==='TEXT'){
    const font=n.fontFamily.startsWith('Inter')?'Inter,Segoe UI,Arial':'Microsoft YaHei,Noto Sans SC,Arial';
    const anchor=n.textAlignHorizontal==='CENTER'?'middle':n.textAlignHorizontal==='RIGHT'?'end':'start';
    const tx=n.x+(anchor==='middle'?n.width/2:anchor==='end'?n.width:0);const lh=n.lineHeight.value;
    return `<text x="${tx}" y="${n.y+n.fontSize*.88+Math.max(0,lh-n.fontSize)/2}" font-family="${font}" font-size="${n.fontSize}" font-weight="${n.fontWeight}" text-anchor="${anchor}" fill="${fill}">${n.characters.split('\n').map((s,i)=>`<tspan x="${tx}" dy="${i?lh:0}">${esc(s)}</tspan>`).join('')}</text>`;
  }
  const content=`<rect width="${n.width}" height="${n.height}" rx="${n.cornerRadius||0}" fill="${fill}" stroke="${stroke}" stroke-width="${n.strokeWeight||0}"/>${(n.children??[]).map(renderSVG).join('')}`;
  return `<g transform="translate(${n.x} ${n.y})"${n.opacity!==undefined?` opacity="${n.opacity}"`:''}>${content}</g>`;
}
function fullSVG(root){return `<svg xmlns="http://www.w3.org/2000/svg" width="${root.width}" height="${root.height}" viewBox="0 0 ${root.width} ${root.height}">${renderSVG(root)}</svg>`;}
fs.mkdirSync(path.join(OUT,'layers'),{recursive:true});fs.mkdirSync(path.join(OUT,'previews'),{recursive:true});
for(const [id,fn,x,y] of screens){
 const root=fn();const source=`layers/${id}.json`;fs.writeFileSync(path.join(OUT,source),JSON.stringify(reverseForImporter(root)));
 fs.writeFileSync(path.join(OUT,'previews',`${id}.svg`),fullSVG(root));manifest.push({id,name:root.name,x,y,width:root.width,height:root.height,layers:count(root),source});
}
fs.writeFileSync(path.join(OUT,'manifest.json'),JSON.stringify({page:'BotHub · 工作区重设计',screens:manifest},null,2));
fs.writeFileSync(path.join(OUT,'tokens.json'),JSON.stringify({colors:C,spacing:[4,8,12,16,20,24,32,40,48],radii:[8,10,12,16],type:{display:62,title:30,section:18,body:14,helper:12,caption:11},sizes:{desktop:[1440,960],mobile:[390,844]},references:['https://x.ai/bot','https://x.ai/news/grok-bot-1-0','https://openbot.run/app-preview','https://openbot.run/guides/ai-workspace-vs-chat']},null,2));
const cards=manifest.map(m=>`<button class="card" data-screen="${m.id}" onclick="openScreen('${m.id}')"><img src="previews/final/${m.id}.png" alt="${m.name}"/><span>${m.name}</span></button>`).join('');
fs.writeFileSync(path.join(OUT,'index.html'),`<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>BotHub UI / 设计预览</title><style>*{box-sizing:border-box}body{margin:0;background:#101214;color:#f0f1ee;font:14px/1.7 Inter,"Microsoft YaHei",sans-serif}header{padding:42px 4vw 26px;border-bottom:1px solid #303237}header small{letter-spacing:.18em;color:#c5ee8a}h1{font-size:32px;margin:8px 0}p{color:#a2a6ad}main{padding:32px 4vw;display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:26px}.card{appearance:none;border:1px solid #303237;background:#1b1c1f;border-radius:12px;color:inherit;padding:0;overflow:hidden;text-align:left;cursor:pointer}.card img{display:block;width:100%;aspect-ratio:1.5;object-fit:contain;background:#111214}.card span{display:block;padding:14px 18px;font:inherit}.card:hover{border-color:#c5ee8a}dialog{border:1px solid #303237;border-radius:12px;background:#151618;color:#f0f1ee;width:calc(100vw - 48px);max-width:1500px;padding:0}dialog::backdrop{background:#000c}.toolbar{position:sticky;top:0;display:flex;gap:16px;align-items:center;background:#111214;padding:14px 20px}.toolbar button{background:#232529;border:1px solid #303237;color:#fff;padding:8px 14px;border-radius:8px;cursor:pointer}.toolbar span{flex:1}#full{display:block;margin:auto;width:100%;max-height:calc(100vh - 145px);object-fit:contain}a{color:#c5ee8a}@media(max-width:900px){main{grid-template-columns:repeat(2,minmax(0,1fr))}}@media(max-width:600px){main{grid-template-columns:1fr}}</style><header><small>BOT HUB / WORKSPACE REDESIGN</small><h1>BotHub · 工作区重设计</h1><p>9 个桌面场景、4 个手机流程与视觉规范。参考 Grokbot 与 OpenBot，为现有功能设计。示例内容用于视觉评审。</p></header><main>${cards}</main><dialog id="viewer"><div class="toolbar"><button onclick="move(-1)">← 上一页</button><span id="title"></span><button onclick="move(1)">下一页 →</button><button onclick="viewer.close()">关闭</button></div><img id="full"/></dialog><script>const screens=${JSON.stringify(manifest)};let at=0;const viewer=document.getElementById('viewer');function openScreen(id){at=screens.findIndex(s=>s.id===id);draw();if(!viewer.open)viewer.showModal()}function draw(){document.getElementById('title').textContent=screens[at].name;document.getElementById('full').src='previews/final/'+screens[at].id+'.png'}function move(n){at=(at+n+screens.length)%screens.length;draw()}document.addEventListener('keydown',e=>{if(viewer.open){if(e.key==='ArrowRight')move(1);if(e.key==='ArrowLeft')move(-1)}})</script></html>`);
console.log(JSON.stringify({output:OUT,screens:manifest.length,layers:manifest.reduce((sum,s)=>sum+s.layers,0),manifest:manifest.map(m=>({id:m.id,layers:m.layers}))},null,2));
}

export { C, box, rect, text, icon, avatar, browser, filesScreen, tasksScreen, routinesScreen, botSettingsScreen, appSettingsScreen, newBotScreen, signInScreen, mobileBots, mobileChat, mobileWorkspace, mobileManual, designSystem, cover };
