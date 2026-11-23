export const ICONS={
  pin:'<path d="m15 3 6 6-4 1-3 5-5-5 5-3Z"/><path d="m9 15-6 6"/>',
  rename:'<path d="m15 4 5 5M4 20l4-1L20 7a2 2 0 0 0-3-3L5 16Z"/>',
  workspace:'<rect x="3" y="4" width="18" height="13" rx="2"/><path d="M8 21h8m-4-4v4"/>',
  settings:'<path d="M4 6h16M4 12h16M4 18h16"/><circle cx="9" cy="6" r="2"/><circle cx="15" cy="12" r="2"/><circle cx="9" cy="18" r="2"/>',
  routines:'<path d="m17 2 4 4-4 4M3 11V8a2 2 0 0 1 2-2h16M7 22l-4-4 4-4m14-1v3a2 2 0 0 1-2 2H3"/>',
  delete:'<path d="M3 6h18M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7m4-7v7"/>',
  copy:'<rect x="8" y="8" width="12" height="13" rx="2"/><path d="M16 8V3H3v13h5"/>',
  quote:'<path d="M10 6H4v7h5c0 3-1 4-4 5m15-12h-6v7h5c0 3-1 4-4 5"/>',
  markdown:'<rect x="2" y="5" width="20" height="14" rx="2"/><path d="M5 15V9l3 3 3-3v6m5-6v6m-2-2 2 2 2-2"/>',
  retry:'<path d="M20 7v5h-5M4 17v-5h5"/><path d="M19 11a7 7 0 0 0-12-6L4 8m16 8-3 3a7 7 0 0 1-12-6"/>',
  edit:'<path d="m15 4 5 5M4 20l4-1L20 7a2 2 0 0 0-3-3L5 16Z"/><path d="M12 21h9"/>',
};
export const BOT_ACTIONS=[
  {id:'pin',label:'置顶',icon:'pin'},
  {id:'rename',label:'重命名',icon:'rename'},
  {separator:true},
  {id:'workspace',label:'打开工作区',icon:'workspace'},
  {id:'settings',label:'Bot 设置',icon:'settings'},
  {id:'routines',label:'定时例程',icon:'routines'},
  {separator:true},
  {id:'delete',label:'删除 Bot…',icon:'delete',danger:true},
];
export function messageActions(role,{busy=false}={}){
  return [
    {id:'copy',label:'复制文本',icon:'copy'},
    {id:'quote',label:'引用回复',icon:'quote'},
    ...(role==='assistant'?[{id:'markdown',label:'复制 Markdown',icon:'markdown'},{id:'retry',label:'重新生成',icon:'retry',disabled:busy,hint:busy?'运行中':''}]:[{id:'edit',label:'编辑并重发',icon:'edit'}]),
    {separator:true},
    {id:'delete',label:'删除消息…',icon:'delete',danger:true},
  ];
}
export function svgIcon(id,color='currentColor',size=14){return `<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="${color}" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">${ICONS[id]||ICONS.copy}</svg>`;}

export function buildContextScenes(roots,{C,box,rect,text}){
  const t=(p,s,x,y,w,size=12,col=C.text,weight=400,lh=20,extra={})=>text(p,s,x,y,w,size,col,weight,lh,extra);
  function ic(p,id,x,y,col=C.muted,size=14){const n={type:'SVG',name:`Icon/${id}`,x,y,width:size,height:size,svg:svgIcon(id,col,size)};p.children.push(n);return n;}
  function menu(p,name,x,y,actions){
    const height=12+actions.reduce((n,a)=>n+(a.separator?9:30),0);
    const m=box(p,name,x,y,196,height,C.raised,8,C.line);
    let top=6;
    for(const a of actions){
      if(a.separator){rect(m,'Menu separator',8,top+4,180,1,C.line);top+=9;continue;}
      const row=box(m,`Menu item/${a.id}`,5,top,186,30,a.id==='rename'?C.panel:null,4);
      const col=a.disabled?C.faint:a.danger?C.red:C.text;
      ic(row,a.icon,8,8,col);t(row,a.label,31,5,a.hint?96:145,12,col);
      if(a.hint)t(row,a.hint,130,6,48,10,C.faint,400,18,{textAlignHorizontal:'RIGHT'});
      top+=30;
    }
    return m;
  }
  function sheet(p,name,title,actions){
    const rows=actions.filter(a=>!a.separator);
    const height=80+rows.length*44;
    const y=844-height;
    const s=box(p,name,0,y,390,height,C.raised,12,C.line);
    rect(s,'Sheet handle',176,10,38,3,C.faint,2);
    t(s,title,20,27,350,13,C.text,500,22);
    rect(s,'Sheet divider',16,60,358,1,C.line);
    rows.forEach((a,i)=>{const row=box(s,`Menu item/${a.id}`,8,66+i*44,374,44,null,6);const col=a.disabled?C.faint:a.danger?C.red:C.text;ic(row,a.icon,12,14,col,16);t(row,a.label,44,11,270,13,col,400,22);if(a.hint)t(row,a.hint,296,13,58,10,C.faint,400,20,{textAlignHorizontal:'RIGHT'});});
    rect(s,'Home indicator',130,height-10,130,4,C.muted,2);return s;
  }
  function shade(p){rect(p,'Context backdrop',0,0,p.width,p.height,'#000000',0,{opacity:.46});}
  function focus(p,x,y,w,h){return box(p,'Context target',x,y,w,h,null,7,C.accent);}
  function confirm(p,kind){
    shade(p);
    const d=box(p,'Delete confirmation',520,343,400,214,C.panel,10,C.line);
    t(d,kind==='bot'?'删除「代码助手」？':'删除这条消息？',20,19,360,16,C.text,600,28);
    t(d,kind==='bot'?'对话和工作区文件也会删除。\n此操作无法撤销。':'只删除这条消息，已保存的文件保留。\n此操作无法撤销。',20,65,360,12,C.muted,400,22);
    for(const [label,x,w,danger]of [['取消',202,74,false],['删除',286,94,true]]){const b=box(d,`Button/${label}`,x,160,w,32,danger?C.red:C.raised,6,danger?null:C.line);t(b,label,8,6,w-16,12,danger?C.accentInk:C.text,danger?600:400,20,{textAlignHorizontal:'CENTER'});}
  }
  const out=[];
  function add(id,base,name,x,y,fn){const root=structuredClone(roots[base]);root.name=name;fn(root);out.push({id,root,x,y});}
  add('11-bot-menu','01-conversation','11 / Bot 右键菜单',0,5040,p=>{focus(p,58,273,196,54);menu(p,'Bot context menu',246,295,BOT_ACTIONS);});
  add('12-message-menu','01-conversation','12 / Bot 消息右键菜单',1520,5040,p=>{focus(p,340,246,706,38);menu(p,'Assistant message context menu',682,278,messageActions('assistant',{busy:true}));});
  add('13-user-message-menu','01-conversation','13 / 用户消息右键菜单',3040,5040,p=>{focus(p,481,122,557,68);menu(p,'User message context menu',818,180,messageActions('user'));});
  add('14-delete-bot','01-conversation','14 / 删除 Bot 确认',0,6060,p=>confirm(p,'bot'));
  add('15-delete-message','01-conversation','15 / 删除消息确认',1520,6060,p=>confirm(p,'message'));
  add('m05-bot-menu','m01-bots','M05 / Bot 长按菜单',0,7080,p=>{shade(p);const row=p.children.find(n=>n.name==='Bot/代码助手');p.children.push(structuredClone(row));sheet(p,'Bot action sheet','代码助手',BOT_ACTIONS);});
  add('m06-message-menu','m02-chat','M06 / 消息长按菜单',470,7080,p=>{shade(p);const msg=p.children.find(n=>n.characters==='已核对来源，正在整理报告。');p.children.push(structuredClone(msg));sheet(p,'Message action sheet','消息',messageActions('assistant',{busy:true}));});
  return out;
}
