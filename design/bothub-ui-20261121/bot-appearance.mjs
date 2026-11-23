export const BOT_COLORS=[
  {id:'blue',name:'蓝色',hex:'#369CE8'}, {id:'red',name:'珊瑚红',hex:'#EF665C'},
  {id:'orange',name:'橙色',hex:'#E8A349'}, {id:'yellow',name:'黄色',hex:'#E8C65B'},
  {id:'lime',name:'草绿',hex:'#9EC650'}, {id:'mint',name:'薄荷绿',hex:'#60B79B'},
  {id:'teal',name:'青色',hex:'#40B5BA'}, {id:'indigo',name:'靛蓝',hex:'#7A85E8'},
  {id:'purple',name:'紫色',hex:'#B183E8'}, {id:'pink',name:'粉色',hex:'#DA7BAE'},
];
export const BOT_SHAPES=[
  {id:'square',name:'方形',path:'M30 12C17 12 12 20 12 35L13 68C14 82 21 87 36 87L68 86C82 85 88 78 88 63L87 32C86 17 78 11 63 11Z',eyeY:43},
  {id:'round',name:'圆形',path:'M50 10C27 10 10 27 10 51C10 76 27 88 50 88C74 88 90 73 90 50C90 27 74 10 50 10Z',eyeY:43},
  {id:'capsule',name:'胶囊',path:'M34 23C17 23 9 34 9 52C9 70 20 81 37 81H65C83 81 91 70 91 52C91 34 81 23 64 23Z',eyeY:45},
  {id:'triangle',name:'三角',path:'M42 16C47 7 55 8 60 17L88 67C95 80 87 88 74 88H26C12 88 7 79 14 66Z',eyeY:52},
  {id:'hexagon',name:'六边',path:'M34 12C31 12 28 14 26 18L10 44C7 48 7 53 10 57L27 83C29 87 33 89 38 89H63C68 89 71 87 74 83L90 57C93 53 93 48 90 44L74 18C71 14 68 12 64 12Z',eyeY:43},
  {id:'flower',name:'花形',path:'M50 17C62 3 76 12 76 26C95 25 99 43 87 53C99 68 87 84 73 80C68 97 49 98 42 84C24 94 11 81 18 65C0 59 5 39 20 35C17 18 37 7 50 17Z',eyeY:45},
];
export const BOT_DEFAULTS={
  '研究助手':{color:'blue',shape:'square',status:'working'},
  '写作搭档':{color:'red',shape:'capsule',eyes:'curious',status:'waiting'},
  '代码助手':{color:'mint',shape:'hexagon',eyes:'focused',status:'idle'},
  '通用助手':{color:'purple',shape:'round',eyes:'round',status:'idle'},
};
export const BOT_EFFECTS=[{id:'flat',name:'平面'},{id:'volume',name:'立体'}];
export const BOT_EYES=[
  {id:'natural',name:'自然'},{id:'round',name:'圆眼'},{id:'bean',name:'豆豆'},{id:'slim',name:'细长'},
  {id:'dot',name:'点点'},{id:'focused',name:'专注'},{id:'curious',name:'好奇'},{id:'happy',name:'开心'},
  {id:'sleepy',name:'困倦'},{id:'surprised',name:'惊讶'},{id:'wink',name:'眨眼'},{id:'sideeye',name:'侧目'},
  {id:'sparkle',name:'星星'},{id:'playful',name:'俏皮'},{id:'calm',name:'平静'},{id:'concerned',name:'担心'},
];
export const BOT_STATES=[{id:'idle',name:'空闲'},{id:'working',name:'工作中'},{id:'waiting',name:'等待确认'},{id:'success',name:'完成'},{id:'error',name:'出错'},{id:'paused',name:'暂停'}];
export function normalizeAppearance(value={}){value=value&&typeof value==='object'?value:{};return {color:BOT_COLORS.some(c=>c.id===value.color)?value.color:'blue',shape:BOT_SHAPES.some(s=>s.id===value.shape)?value.shape:'square',style:BOT_EFFECTS.some(s=>s.id===value.style)?value.style:'volume',eyes:BOT_EYES.some(e=>e.id===value.eyes)?value.eyes:'natural',followState:value.followState!==false};}
export function resolveEyes(eyes='natural',state='idle',followState=true){
  if(!followState)return eyes;
  if(state==='success')return 'happy';
  if(state==='error')return 'concerned';
  return eyes==='natural'?({working:'focused',waiting:'curious',paused:'sleepy'}[state]||'natural'):eyes;
}
function mix(hex,to,amount){return '#'+[1,3,5].map(i=>Math.round(parseInt(hex.slice(i,i+2),16)*(1-amount)+to*amount).toString(16).padStart(2,'0')).join('');}
function expressionSVG(expression,y,ink){
  const dark='#192C37',white='#FFF4DF';
  const oval=(x,cy,rx,ry,fill=ink)=>`<ellipse cx="${x}" cy="${cy}" rx="${rx}" ry="${ry}" fill="${fill}"/>`;
  const line=(d,width=3.8)=>`<path d="${d}" stroke="${ink}" stroke-width="${width}" stroke-linecap="round" stroke-linejoin="round"/>`;
  const pupils=(left,right,r=2.8)=>`<g data-part="pupils">${oval(left[0],left[1],r,r,dark)}${oval(right[0],right[1],r,r,dark)}</g>`;
  const open=(rx=7,ry=9,lx=37,ly=y,rxPos=63,ryPos=y)=>oval(lx,ly,rx,ry,white)+oval(rxPos,ryPos,rx,ry,white);
  let eyes='',brows='';
  switch(expression){
    case 'round': eyes=open(8.8,9)+pupils([37,y+1],[63,y+1],3.5);break;
    case 'bean': eyes=`<path d="M30 ${y-5} C28 ${y-12} 39 ${y-15} 43 ${y-7} C48 ${y+3} 40 ${y+13} 33 ${y+8} C29 ${y+5} 31 ${y} 30 ${y-5}Z M58 ${y-5} C56 ${y-12} 67 ${y-15} 71 ${y-7} C76 ${y+3} 68 ${y+13} 61 ${y+8} C57 ${y+5} 59 ${y} 58 ${y-5}Z" fill="${ink}"/>`;break;
    case 'slim': eyes=oval(39,y,2.8,11)+oval(61,y,2.8,11);break;
    case 'dot': eyes=oval(36,y+2,4,4)+oval(64,y+2,4,4);break;
    case 'focused': eyes=`<path d="M29 ${y-3} H45 V${y+1} C45 ${y+13} 29 ${y+13} 29 ${y+1}Z M55 ${y-3} H71 V${y+1} C71 ${y+13} 55 ${y+13} 55 ${y+1}Z" fill="${white}"/>`+pupils([38,y+3],[64,y+3],3.1);break;
    case 'curious': eyes=oval(36,y+2,6.2,7,white)+oval(64,y-2,8.1,10.5,white)+pupils([37,y+1],[65,y-3],2.8);brows=line(`M58 ${y-18} Q65 ${y-22} 72 ${y-17}`,2.8);break;
    case 'happy': eyes=line(`M28 ${y+3} Q36 ${y-12} 44 ${y+3} M56 ${y+3} Q64 ${y-12} 72 ${y+3}`,4.5);break;
    case 'sleepy': eyes=`<path d="M28 ${y+1} H44 Q43 ${y+10} 36 ${y+10} Q29 ${y+10} 28 ${y+1}Z M56 ${y+1} H72 Q71 ${y+10} 64 ${y+10} Q57 ${y+10} 56 ${y+1}Z" fill="${white}"/>`+pupils([36,y+5],[64,y+5],2.4);break;
    case 'surprised': eyes=open(9.6,12)+pupils([37,y],[63,y],2.7);break;
    case 'wink': eyes=line(`M28 ${y+1} Q36 ${y+7} 44 ${y-1}`,4.2)+oval(64,y,7,9,white)+`<g data-part="pupils">${oval(65,y,3,3,dark)}</g>`;break;
    case 'sideeye': eyes=open(8.2,8)+pupils([41,y],[67,y],3.3);break;
    case 'sparkle': eyes=`<path d="M36 ${y-12} L39 ${y-3} L47 ${y} L39 ${y+3} L36 ${y+12} L33 ${y+3} L25 ${y} L33 ${y-3}Z M64 ${y-12} L67 ${y-3} L75 ${y} L67 ${y+3} L64 ${y+12} L61 ${y+3} L53 ${y} L61 ${y-3}Z" fill="${ink}"/>`;break;
    case 'playful': eyes=oval(35,y-2,6.5,9.5,white)+`<g data-part="pupils">${oval(34,y-3,2.8,2.8,dark)}</g>`+line(`M56 ${y+4} Q64 ${y-7} 72 ${y+2}`,4.2);break;
    case 'calm': eyes=line(`M29 ${y+1} H43 M57 ${y+1} H71`,4.5);break;
    case 'concerned': eyes=open(6.5,8)+pupils([37,y-1],[63,y-1],2.8);brows=line(`M28 ${y-13} L43 ${y-18} M57 ${y-18} L72 ${y-13}`,3);break;
    default: eyes=oval(37,y,5.3,9)+oval(63,y,5.3,9);
  }
  return `<g data-part="expression" data-expression="${expression}">${brows}<g data-part="eyes">${eyes}</g></g>`;
}
let svgSerial=0;
export function creatureSVG(appearance={},options={}){
  const a=normalizeAppearance(appearance),color=BOT_COLORS.find(c=>c.id===a.color),shape=BOT_SHAPES.find(s=>s.id===a.shape),id='creature-'+(++svgSerial);
  const pose=options.pose==='working'?'translate(0 -1.5) rotate(-1.5 50 78)':'';
  const state=options.state||(options.pose==='working'?'working':'idle'),expression=resolveEyes(a.eyes,state,a.followState),flat=a.style==='flat';
  const brightness=[1,3,5].map(i=>parseInt(color.hex.slice(i,i+2),16)).reduce((sum,v,i)=>sum+v*[.2126,.7152,.0722][i],0);
  const ink=flat&&brightness>155?'#172B32':'#FFF3D9';
  const defs=flat?'':`<defs><radialGradient id="${id}" cx=".28" cy=".2" r=".95"><stop stop-color="${mix(color.hex,255,.34)}"/><stop offset=".52" stop-color="${color.hex}"/><stop offset="1" stop-color="${mix(color.hex,0,.26)}"/></radialGradient><clipPath id="${id}-clip"><path d="${shape.path}"/></clipPath></defs>`;
  const shadow=flat?'':`<ellipse data-part="shadow" cx="50" cy="93" rx="25" ry="4" fill="#000000" opacity=".2"/>`;
  const body=flat?`<path data-part="surface" d="${shape.path}" fill="${color.hex}"/>`:`<path data-part="surface" d="${shape.path}" fill="url(#${id})" stroke="${mix(color.hex,255,.2)}" stroke-width="1.2"/><g clip-path="url(#${id}-clip)"><path d="M20 30C24 16 40 14 57 16" stroke="#FFFFFF" stroke-opacity=".26" stroke-width="4" stroke-linecap="round"/><path d="M18 76C41 87 67 85 83 69" stroke="${mix(color.hex,0,.3)}" stroke-opacity=".16" stroke-width="5" stroke-linecap="round"/></g>`;
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100" width="100" height="100" fill="none" aria-hidden="true" data-effect="${a.style}" data-eyes="${a.eyes}" data-follow-state="${a.followState}">${defs}${shadow}<g data-part="body" transform="${pose}">${body}<g data-part="gaze">${expressionSVG(expression,shape.eyeY,ink)}</g></g></svg>`;
}

export function applyAvatarDesign(root,id,helpers){
  const {C,box,rect,text}=helpers,avatars=[];
  const skip=['00-overview','09-sign-in'].includes(id);
  let systemIndex=0;
  function walk(n,path=[],parent=null){
    if(n.name==='Bot avatar'&&!skip){
      const key=parent?.name.startsWith('Bot/')?parent.name.slice(4):id==='08-new-bot'?'通用助手':id==='10-design-system'?Object.keys(BOT_DEFAULTS)[systemIndex++%4]:'研究助手';
      const defaults=BOT_DEFAULTS[key]||BOT_DEFAULTS['研究助手'];
      const status=['02-takeover','m04-takeover'].includes(id)?'paused':defaults.status;
      const before={path:[...path,n.name],x:n.x,y:n.y,width:n.width,height:n.height};
      n.fills=[];n.cornerRadius=0;
      n.children=[{type:'SVG',name:`Creature/${defaults.color}/${defaults.shape}/${status}`,x:0,y:0,width:n.width,height:n.height,svg:creatureSVG(defaults,{state:status,pose:status==='working'?'working':''})}];
      avatars.push({screen:id,key,status,appearance:normalizeAppearance(defaults),...before,tree:structuredClone({...n,x:0,y:0})});return;
    }
    for(const c of n.children||[])walk(c,[...path,n.name],n);
  }
  walk(root);
  if(id==='08-new-bot'){
    const old=root.children.find(n=>n.name==='New Bot dialog'),newDialog=appearanceDialog(false,helpers);
    root.children[root.children.indexOf(old)]=newDialog;
  }
  return avatars;
}

export function appearanceDialog(mobile,{C,box,rect,text},options={}){
  const w=mobile?366:448,h=mobile?670:576,inner=w-48;
  const a=normalizeAppearance(options),tab=options.tab||'shape';
  const d=box(null,'New Bot dialog',mobile?12:496,mobile?87:162,w,h,C.panel,10,C.line);
  const t=(s,x,y,width=inner,size=12,col=C.text,weight=400,lh=20)=>text(d,s,x,y,width,size,col,weight,lh);
  t('新建 Bot',24,19,inner-30,17,C.text,600,28);t('×',w-40,18,20,20,C.muted,400,28);
  const preview=box(d,'Appearance preview',(w-64)/2,58,64,64);
  preview.children.push({type:'SVG',name:`Creature/${a.style}/${a.eyes}/working`,x:0,y:0,width:64,height:64,svg:creatureSVG(a,{state:'working',pose:'working'})});
  t('效果',24,65,112,11,C.muted,500,18);
  const effects=box(d,'Effect choices',24,92,112,26,C.bg,5,C.line);
  BOT_EFFECTS.forEach((effect,i)=>{const selected=effect.id===a.style;if(selected)box(effects,'Selected effect',2+i*54,2,54,22,C.raised,4);text(effects,effect.name,i*54,4,58,10,selected?C.text:C.faint,selected?500:400,18,{textAlignHorizontal:'CENTER'});});
  t('预览状态',w-120,65,96,11,C.muted,500,18);
  const play=box(d,'Select/预览状态',w-120,92,96,26,C.raised,5,C.line);text(play,'工作中',8,3,66,10,C.text,400,18);text(play,'⌄',76,3,12,10,C.muted,400,18);
  t('颜色',24,136,inner,11,C.muted,500,18);
  BOT_COLORS.forEach((color,i)=>{
    const columns=mobile?5:10,cell=inner/columns;
    const x=24+(i%columns)*cell+(cell-20)/2,y=166+Math.floor(i/columns)*40;
    if(color.id===a.color)rect(d,'Selected color ring',x-4,y-4,28,28,C.accent,14);
    if(color.id===a.color)rect(d,'Color ring inset',x-2,y-2,24,24,C.panel,12);
    rect(d,`Color/${color.id}`,x,y,20,20,color.hex,10);
  });
  const shift=mobile?40:0;
  ['形状','眼神'].forEach((label,i)=>{const selected=(i===0&&tab==='shape')||(i===1&&tab==='eyes');t(label,24+i*58,204+shift,40,11,selected?C.text:C.faint,selected?500:400,18);if(selected)rect(d,'Selected appearance tab',24+i*58,225+shift,30,1,C.accent);});
  if(tab==='eyes'){
    t(BOT_EYES.find(e=>e.id===a.eyes).name,w-194,205+shift,36,10,C.muted,400,18);
    t('↻',w-155,203+shift,22,15,C.muted,400,20);
    rect(d,'Follow state switch',w-126,207+shift,22,12,a.followState?C.accent:C.line,6);
    rect(d,'Follow state thumb',w-(a.followState?115:124),209+shift,8,8,a.followState?C.accentInk:C.muted,4);
    t('随状态',w-98,205+shift,74,10,C.muted,400,18);
  }
  (tab==='shape'?BOT_SHAPES:BOT_EYES).forEach((option,i)=>{
    const eyeTab=tab==='eyes',columns=eyeTab?(mobile?4:8):(mobile?3:6),gap=eyeTab?6:8,width=(inner-gap*(columns-1))/columns,height=eyeTab?34:46;
    const selected=option.id===(tab==='shape'?a.shape:a.eyes);
    const choice=box(d,`${tab==='shape'?'Shape':'Eyes'}/${option.id}`,24+(i%columns)*(width+gap),230+shift+Math.floor(i/columns)*(height+gap),width,height,selected?C.accentBg:C.bg,6,selected?C.accent:C.line);
    const appearance={...a,...(tab==='shape'?{shape:option.id}:{eyes:option.id})};
    const size=eyeTab?32:25;
    choice.children.push({type:'SVG',name:`Creature/${a.style}/${option.id}/idle`,x:(width-size)/2,y:eyeTab?1:3,width:size,height:size,svg:creatureSVG(appearance,{state:'idle'})});
    if(!eyeTab)text(choice,option.name,2,29,width-4,9,selected?C.text:C.muted,400,15,{textAlignHorizontal:'CENTER'});
  });
  t('名称',24,mobile?436:310,inner,11,C.muted,500,18);
  const name=box(d,'Field/名称',24,mobile?460:334,inner,34,C.bg,6,C.line);text(name,'例如：研究助手',10,7,inner-20,12,C.faint,400,20);
  t('分工',24,mobile?504:380,inner,11,C.muted,500,18);
  const role=box(d,'Field/分工',24,mobile?526:404,inner,mobile?56:60,C.bg,6,C.line);text(role,'例如：核对资料并附来源链接',10,9,inner-20,12,C.faint,400,20);
  t('分工会发送给模型，请勿填写密钥。',24,mobile?590:478,inner,10,C.faint,400,18);
  for(const[label,x,width,primary]of [['取消',w-232,74,false],['创建 Bot',w-148,124,true]]){const b=box(d,`Button/${label}`,x,mobile?614:520,width,32,primary?C.accent:C.raised,6,primary?null:C.line);text(b,label,8,6,width-16,12,primary?C.accentInk:C.text,primary?600:400,20,{textAlignHorizontal:'CENTER'});}
  return d;
}

export function buildAppearanceScenes(roots,helpers){
  const {C,box,rect,text}=helpers;
  const mobile=structuredClone(roots['m01-bots']);mobile.name='M07 / 新建 Bot · 外观';rect(mobile,'Creation backdrop',0,0,390,844,'#000000',0,{opacity:.52});mobile.children.push(appearanceDialog(true,helpers,{style:'flat',eyes:'curious',tab:'eyes'}));
  const guide=box(null,'16 / Bot 外观与动作',0,0,1440,900,C.bg,0,null,{clipsContent:true});
  text(guide,'Bot 外观与动作',48,34,1344,22,C.text,600,34);text(guide,'10 种颜色 · 6 种形状',48,83,1344,12,C.muted,400,22);
  const states=[['idle','空闲','偶尔眨眼，轻微呼吸'],['working','工作中','视线扫动，小幅轻摆'],['waiting','等待确认','抬眼，轻轻侧头'],['paused','暂停','半闭眼，停止动作']];
  states.forEach(([state,label,description],i)=>{
    const card=box(guide,`Motion/${state}`,48+i*340,140,316,260,C.panel,10,C.line);
    const av=box(card,'Bot avatar',110,30,96,96);av.children.push({type:'SVG',name:`Creature/blue/square/${state}`,x:0,y:0,width:96,height:96,svg:creatureSVG({color:'blue',shape:'square'},{state,pose:state==='working'?'working':''})});
    text(card,label,24,153,268,15,C.text,500,26,{textAlignHorizontal:'CENTER'});text(card,description,24,193,268,11,C.muted,400,20,{textAlignHorizontal:'CENTER'});
  });
  text(guide,'形状',48,448,1344,14,C.text,500,24);
  BOT_SHAPES.forEach((s,i)=>{const x=48+i*228;const av=box(guide,`Shape preview/${s.id}`,x+40,500,80,80);av.children.push({type:'SVG',name:`Creature/purple/${s.id}/idle`,x:0,y:0,width:80,height:80,svg:creatureSVG({color:'purple',shape:s.id})});text(guide,s.name,x,603,160,12,C.muted,400,22,{textAlignHorizontal:'CENTER'});});
  text(guide,'颜色',48,674,1344,14,C.text,500,24);BOT_COLORS.forEach((c,i)=>{rect(guide,`Color/${c.id}`,48+i*70,718,28,28,c.hex,14);});
  text(guide,'跟随运行状态；暂停、窗口后台或减少动态效果时停止循环。',48,820,1344,11,C.muted,400,22);
  const flatCreation=structuredClone(roots['08-new-bot']);flatCreation.name='17 / 平面效果与眼神选择';flatCreation.children=flatCreation.children.filter(n=>n.name!=='New Bot dialog');flatCreation.children.push(appearanceDialog(false,helpers,{style:'flat',eyes:'happy',tab:'eyes'}));
  const options=box(null,'18 / 效果与眼神规范',0,0,1440,900,C.bg,0,null,{clipsContent:true});
  text(options,'效果与眼神',48,30,1344,22,C.text,600,34);text(options,'16 种眼神 · 形状与颜色独立选择',48,74,1344,12,C.muted,400,22);
  function sample(parent,appearance,state,x,y,size){const a=normalizeAppearance(appearance),av=box(parent,`Expression sample/${a.color}/${a.shape}/${a.style}/${a.eyes}/${state}`,x,y,size,size);av.children.push({type:'SVG',name:`Creature/${a.style}/${a.eyes}/${state}`,x:0,y:0,width:size,height:size,svg:creatureSVG(a,{state,pose:state==='working'?'working':''})});}
  BOT_EFFECTS.forEach((effect,i)=>{const c=box(options,`Effect/${effect.id}`,48+i*684,118,660,152,C.panel,8,C.line);sample(c,{style:effect.id,eyes:'round'},'idle',34,23,104);text(c,effect.name,174,38,438,18,C.text,500,28);text(c,i===0?'纯色，无高光和投影':'渐变、高光与投影',174,80,438,12,C.muted,400,22);});
  text(options,'眼神',48,294,1344,14,C.text,500,24);
  BOT_EYES.forEach((eyes,i)=>{const width=157.5,c=box(options,`Eyes/${eyes.id}`,48+(i%8)*169.5,330+Math.floor(i/8)*138,width,122,C.panel,6,C.line);sample(c,{style:'flat',eyes:eyes.id},'idle',(width-60)/2,9,60);text(c,eyes.name,10,86,width-20,12,C.muted,400,22,{textAlignHorizontal:'CENTER'});});
  text(options,'随状态变化',48,620,1344,14,C.text,500,24);text(options,'关闭后保留所选眼神；动作仍跟随工作状态。',760,622,632,11,C.muted,400,22,{textAlignHorizontal:'RIGHT'});
  const descriptions=['放松、偶尔眨眼','专注、扫动视线','抬眼、轻轻侧头','眯眼笑、轻弹一次','担心、停止轻摆','半闭眼、停止动作'];
  BOT_STATES.forEach((state,i)=>{const c=box(options,`State/${state.id}`,48+i*228,660,204,164,C.panel,6,C.line);sample(c,{style:'flat'},state.id,70,10,64);text(c,state.name,12,87,180,12,C.text,500,22,{textAlignHorizontal:'CENTER'});text(c,descriptions[i],12,122,180,10,C.muted,400,18,{textAlignHorizontal:'CENTER'});});
  text(options,'完成与出错仅由明确状态触发；暂停、后台与减少动态效果会停止循环。',48,853,1344,11,C.muted,400,22);
  return [{id:'16-avatar-motion',root:guide,x:3040,y:6060},{id:'m07-new-bot',root:mobile,x:940,y:7080},{id:'17-flat-eyes',root:flatCreation,x:0,y:8040},{id:'18-eye-system',root:options,x:1520,y:8040}];
}
