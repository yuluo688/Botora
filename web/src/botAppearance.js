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

