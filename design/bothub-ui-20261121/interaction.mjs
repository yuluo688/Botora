import {BOT_ACTIONS,messageActions,svgIcon} from './context-menus.mjs?v=6';
import {BOT_COLORS,BOT_SHAPES,BOT_DEFAULTS,BOT_EFFECTS,BOT_EYES,BOT_STATES,normalizeAppearance,resolveEyes,creatureSVG} from './bot-appearance.mjs?v=10';

const $=id=>document.getElementById(id);
const params=new URLSearchParams(location.search);
const scenes=['01-conversation','m01-bots','m02-chat','08-new-bot','m07-new-bot','17-flat-eyes','18-eye-system'];
let scene=scenes.includes(params.get('scene'))?params.get('scene'):'01-conversation';
let saved={};try{saved=JSON.parse(localStorage.getItem('bothub-avatar-preview-v7')||'{}');}catch{}
const restored=(Array.isArray(saved.newBots)?saved.newBots:[]).filter(b=>typeof b.key==='string'&&b.key.startsWith('new-')&&typeof b.name==='string').slice(0,24).map(b=>({...b,appearance:normalizeAppearance(b.appearance)}));
const state={names:saved.names||{},pinned:new Set(saved.pinned||[]),deletedBots:new Set(saved.deletedBots||[]),deletedMessages:new Set(),extra:[],draft:'',quote:null,newBots:restored,activeBot:restored.some(b=>b.key===saved.activeBot)?saved.activeBot:'研究助手',statuses:{}};
const templates={};
let root,scale=1,openContext=null,focusReturn=null,press=null,toastTimer,longPressClick=null;
let emptyMode=false;
let systemState='idle';
const botNames=['研究助手','写作搭档','代码助手','通用助手'];
const allBotKeys=()=>[...botNames,...state.newBots.map(b=>b.key)];
const currentName=name=>state.names[name]||state.newBots.find(b=>b.key===name)?.name||name;
const botStatus=key=>state.statuses[key]||BOT_DEFAULTS[key]?.status||'idle';
const statusLabel=key=>BOT_STATES.find(s=>s.id===botStatus(key))?.name||'空闲';
const botAppearance=key=>normalizeAppearance(state.newBots.find(b=>b.key===key)?.appearance||BOT_DEFAULTS[key]);
function setCreature(el,value,status,key){const appearance=normalizeAppearance(value);el.classList.add('bot-creature');if(key)el.dataset.botKey=key;el.dataset.color=appearance.color;el.dataset.shape=appearance.shape;el.dataset.effect=appearance.style;el.dataset.eyes=appearance.eyes;el.dataset.followState=String(appearance.followState);el.dataset.expression=resolveEyes(appearance.eyes,status,appearance.followState);el.dataset.state=status;el.style.setProperty('--blink-delay',-((String(key||appearance.eyes).split('').reduce((a,c)=>a+c.charCodeAt(0),0)%41)/10)+'s');el.innerHTML=creatureSVG(appearance,{state:status});el.setAttribute('aria-hidden','true');return el;}
function persistBots(){try{localStorage.setItem('bothub-avatar-preview-v7',JSON.stringify({newBots:state.newBots,names:state.names,pinned:[...state.pinned],deletedBots:[...state.deletedBots],activeBot:state.activeBot}));}catch{}}
const avatarObserver=new IntersectionObserver(entries=>entries.forEach(({target,isIntersecting})=>target.dataset.offscreen=String(!isIntersecting)));
const isMobile=()=>scene.startsWith('m');
const rgb=p=>`rgba(${Math.round(p.color.r*255)},${Math.round(p.color.g*255)},${Math.round(p.color.b*255)},${p.opacity??1})`;
const cssColor=fills=>fills?.find(f=>f.type==='SOLID')?rgb(fills.find(f=>f.type==='SOLID')):'transparent';

function messageMeta(n,parent){
  if(n.name==='User message')return {id:'user-brief',role:'user',text:n.children.find(c=>c.type==='TEXT')?.characters||''};
  if(n.name==='Follow-up message')return {id:'user-followup',role:'user',text:n.children.find(c=>c.type==='TEXT')?.characters||''};
  if(parent===root&&n.type==='TEXT'&&n.characters.startsWith('已核对'))return {id:'assistant-summary',role:'assistant',text:n.characters};
  if(parent===root&&n.type==='TEXT'&&n.characters.startsWith('接管步骤会'))return {id:'assistant-followup',role:'assistant',text:n.characters};
  return null;
}
function targetMeta(n,parent){
  if(n.name?.startsWith('Bot/'))return {kind:'bot',key:n.name.slice(4)};
  const msg=messageMeta(n,parent);return msg?{kind:'message',...msg}:null;
}
function renderNode(n,parent=null,offset={x:0,y:0}){
  const target=targetMeta(n,parent);
  if(target?.kind==='bot'&&state.deletedBots.has(target.key)||target?.kind==='message'&&state.deletedMessages.has(target.id))return null;
  const el=document.createElement('div');el.className='layer';el.dataset.layer=n.name;
  let {x,y,width,height}=n;
  if(target?.kind==='bot'){
    const sorted=allBotKeys().filter(k=>!state.deletedBots.has(k)).sort((a,b)=>Number(state.pinned.has(b))-Number(state.pinned.has(a)));
    y=(isMobile()?220:145)+sorted.indexOf(target.key)*(isMobile()?79:64);
  }
  Object.assign(el.style,{left:(x-offset.x)+'px',top:(y-offset.y)+'px',width:width+'px',height:height+'px',borderRadius:(n.cornerRadius||0)+'px',opacity:n.opacity??1,background:cssColor(n.fills),overflow:n.clipsContent?'hidden':'visible'});
  if(n.strokes?.length)el.style.boxShadow=`inset 0 0 0 ${n.strokeWeight||1}px ${cssColor(n.strokes)}`;
  const isSample=n.name.startsWith('Expression sample/');
  const isAvatar=n.name==='Bot avatar'||isSample;
  if(isAvatar){
    if(isSample){const [,color,shape,style,eyes,status]=n.name.split('/');setCreature(el,{color,shape,style,eyes},parent?.name.startsWith('Eyes/')?systemState:status);el.setAttribute('role','img');el.removeAttribute('aria-hidden');el.setAttribute('aria-label',BOT_EYES.find(e=>e.id===eyes)?.name+'，'+BOT_STATES.find(s=>s.id===el.dataset.state)?.name);}
    else{const key=parent?.name.startsWith('Bot/')?parent.name.slice(4):state.activeBot;setCreature(el,botAppearance(key),botStatus(key),key);}
  }
  if(n.type==='TEXT'){
    el.classList.add('text-layer');let value=n.characters;
    for(const name of allBotKeys())if(value===name)value=currentName(name);
    const rowKey=parent?.name.startsWith('Bot/')?parent.name.slice(4):null;
    if(rowKey&&n.y>=25&&!/^(今天|\d{2}:\d{2})$/.test(n.characters)&&(state.statuses[rowKey]||rowKey.startsWith('new-')))value=statusLabel(rowKey);
    if(parent?.name==='Compact header'&&n.characters==='研究助手')value=currentName(state.activeBot);
    if((n.characters==='运行中'||n.characters==='正在整理报告')&&state.statuses[state.activeBot])value=statusLabel(state.activeBot);
    el.textContent=value;
    Object.assign(el.style,{fontFamily:n.fontFamily,fontSize:n.fontSize+'px',fontWeight:n.fontWeight,lineHeight:n.lineHeight.value+'px',textAlign:(n.textAlignHorizontal||'LEFT').toLowerCase(),color:cssColor(n.fills),background:'none'});
    if(n.letterSpacing?.unit==='PIXELS')el.style.letterSpacing=n.letterSpacing.value+'px';
    if(parent?.name?.startsWith('Bot/')&&allBotKeys().includes(n.characters))Object.assign(el.style,{whiteSpace:'nowrap',overflow:'hidden',textOverflow:'ellipsis'});
  }else if(n.type==='SVG'){
    el.classList.add('svg-layer');el.innerHTML=n.svg;el.setAttribute('aria-hidden','true');el.style.pointerEvents='none';
  }
  if(target){
    el.dataset.context=target.kind;el.dataset.target=target.kind==='bot'?target.key:target.id;
    el.contextMeta=target;el.tabIndex=0;el.setAttribute('role','button');el.setAttribute('aria-haspopup','menu');
    el.setAttribute('aria-label',target.kind==='bot'?`${currentName(target.key)}，更多操作`:`${target.role==='user'?'你的消息':'Bot 回复'}，更多操作`);
  }
  if(!isAvatar)for(const c of [...n.children||[]].reverse()){if(c.name==='Selected rail'&&target?.key!==state.activeBot)continue;const ch=renderNode(c,n);if(ch)el.append(ch);}
  if(target?.kind==='bot'){
    el.style.background=target.key===state.activeBot?'#202226':'transparent';
    if(target.key.startsWith('new-'))el.onclick=e=>{if(e.button!==0)return;state.activeBot=target.key;state.extra=[];persistBots();showScene(isMobile()?'m02-chat':'01-conversation');};
  }
  if(target?.kind==='bot'&&state.pinned.has(target.key)){const pin=document.createElement('span');pin.className='pin-mark';pin.innerHTML=svgIcon('pin');el.append(pin);}
  if(['Compact message composer','Mobile composer','Message composer'].includes(n.name))el.dataset.composer='true';
  if(n.name==='Button/新建')el.onclick=()=>openCreateDialog();
  return el;
}
async function showScene(next){
  closeMenu(false);scene=next;
  for(const id of new Set([scene,'08-new-bot','m01-bots']))if(!templates[id]){const response=await fetch(`compact/layers/${id}.json?v=10`);if(!response.ok)throw Error('预览加载失败');templates[id]=await response.json();}
  render();
  if(['08-new-bot','m07-new-bot','17-flat-eyes'].includes(scene))openCreateDialog(scene==='17-flat-eyes'?{style:'flat',eyes:'happy',tab:'eyes'}:scene==='m07-new-bot'?{style:'flat',eyes:'curious',tab:'eyes'}:{});
}
function render(){
  avatarObserver.disconnect();
  const newActive=state.newBots.some(b=>b.key===state.activeBot);
  emptyMode=scene!=='18-eye-system'&&(['08-new-bot','17-flat-eyes'].includes(scene)||newActive);
  root=structuredClone(templates[emptyMode&&!isMobile()?'08-new-bot':scene==='m07-new-bot'?'m01-bots':scene]);
  if(emptyMode&&!isMobile()){
    root.children=root.children.filter(n=>!['New Bot dialog','Modal overlay'].includes(n.name));
    const header=root.children.find(n=>n.name==='Compact header');header.children.find(n=>n.type==='TEXT').characters=currentName(state.activeBot);
  }
  function addRows(n){
    const prototype=n.children?.find(c=>c.name==='Bot/通用助手');
    if(prototype)for(const b of state.newBots){const row=structuredClone(prototype);row.name='Bot/'+b.key;row.children.find(c=>c.characters==='通用助手').characters=b.key;n.children.push(row);}
    for(const child of n.children||[])if(!child.name.startsWith('Bot/'))addRows(child);
  }addRows(root);
  if(emptyMode&&isMobile())for(const n of root.children){if(n.type==='TEXT'&&n.y<110&&n.characters==='研究助手')n.characters=currentName(state.activeBot);if(n.type==='TEXT'&&n.y<110&&n.characters==='正在整理报告')n.characters=statusLabel(state.activeBot);}
  const stage=$('stage');stage.replaceChildren();stage.dataset.mobile=String(isMobile());stage.style.width=root.width+'px';stage.style.height=root.height+'px';
  const content=renderNode(root);content.style.left='0';content.style.top='0';stage.append(content);
  const isList=scene==='m01-bots'||scene==='m07-new-bot',isSystem=scene==='18-eye-system';
  if(emptyMode&&isMobile()&&!isList){root.children.filter(n=>n.type==='TEXT'&&n.characters==='研究助手').forEach(n=>n.characters=currentName(state.activeBot));content.replaceChildren(...[...content.children].filter(n=>{const top=parseFloat(n.style.top);return top<110||top>=655;}));const face=document.createElement('div');face.className='bot-creature empty-bot-face';face.dataset.botKey=state.activeBot;face.dataset.state=botStatus(state.activeBot);setCreature(face,botAppearance(state.activeBot),botStatus(state.activeBot),state.activeBot);const title=document.createElement('div');title.className='empty-bot-title';title.textContent='新对话';content.append(face,title);}
  if(!isList&&!emptyMode&&!isSystem){
    const left=isMobile()?0:264,top=isMobile()?114:60,height=isMobile()?525:678,width=isMobile()?390:832;
    const scroll=document.createElement('div');scroll.className='conversation-scroll';Object.assign(scroll.style,{left:left+'px',top:top+'px',height:height+'px',width:width+'px'});
    const inner=document.createElement('div');inner.className='conversation-inner';inner.style.width=width+'px';let bottom=0;
    for(const n of root.children){
      if(n.y<top||n.y>=(isMobile()?655:738)||n.x<left||n.x>=(isMobile()?390:1096))continue;
      const node=[...content.children].find(el=>Math.abs(parseFloat(el.style.left)-n.x)<.01&&Math.abs(parseFloat(el.style.top)-n.y)<.01);
      if(!node)continue;node.style.left=(n.x-left)+'px';node.style.top=(n.y-top)+'px';inner.append(node);bottom=Math.max(bottom,n.y-top+n.height);
    }
    scroll.append(inner);content.append(scroll);
    for(const [index,extra] of state.extra.entries()){
      const id='extra-'+index;if(state.deletedMessages.has(id))continue;
      const e=document.createElement('div');e.className='extra-message';e.textContent=extra;e.style.top=(bottom+20)+'px';
      e.dataset.context='message';e.dataset.target=id;e.contextMeta={kind:'message',id,role:'user',text:extra};e.tabIndex=0;e.setAttribute('role','button');e.setAttribute('aria-haspopup','menu');e.setAttribute('aria-label','你的消息，更多操作');
      if(isMobile()){e.style.right='20px';e.style.maxWidth='304px';}inner.append(e);bottom+=e.offsetHeight+20;
    }
    inner.style.height=Math.max(height,bottom+24)+'px';if(state.extra.length)requestAnimationFrame(()=>scroll.scrollTop=scroll.scrollHeight);
  }
  if(!isList&&!isSystem){renderComposer();if(emptyMode&&state.extra.length){const box=document.createElement('div');box.className='empty-conversation-messages';Object.assign(box.style,{position:'absolute',left:isMobile()?'20px':'304px',top:isMobile()?'120px':'80px',width:isMobile()?'350px':'1050px',maxHeight:isMobile()?'500px':'480px',overflowY:'auto'});for(const value of state.extra){const bubble=document.createElement('div');bubble.textContent=value;Object.assign(bubble.style,{padding:'11px 14px',background:'#202226',borderRadius:'9px',margin:'0 0 12px auto',width:'fit-content',maxWidth:'80%',fontSize:'13px',whiteSpace:'pre-wrap'});box.append(bubble);}content.append(box);content.querySelector('.empty-bot-face')?.remove();content.querySelector('.empty-bot-title')?.remove();}}
  const rowParent=isMobile()?content:content.querySelector('[data-layer="Compact Bot navigation"]');
  const rows=[...rowParent?.children||[]].filter(n=>n.dataset.context==='bot');
  if(rows.length){const scroller=document.createElement('div');scroller.className='bot-list-scroll';Object.assign(scroller.style,{left:isMobile()?'12px':'10px',top:isMobile()?'220px':'145px',width:isMobile()?'366px':'206px',height:isMobile()?'380px':'635px'});const inner=document.createElement('div');inner.className='bot-list-inner';inner.style.height=(rows.length*(isMobile()?79:64))+'px';for(const row of rows){row.style.left='0';row.style.top=(parseFloat(row.style.top)-(isMobile()?220:145))+'px';inner.append(row);}scroller.append(inner);rowParent.append(scroller);if(newActive)requestAnimationFrame(()=>inner.querySelector(`[data-target="${state.activeBot}"]`)?.scrollIntoView({block:'nearest'}));}
  document.querySelectorAll('[data-scene]').forEach(b=>b.setAttribute('aria-pressed',String(b.dataset.scene===scene)));
  fit();
  document.querySelectorAll('.bot-creature').forEach(n=>avatarObserver.observe(n));$('bot-status').value=isSystem?systemState:botStatus(state.activeBot);
}
function fit(){if(!root)return;const viewport=$('viewport');scale=Math.min(1,(viewport.clientWidth-(innerWidth<=600?0:16))/root.width,(viewport.clientHeight-(innerWidth<=600?0:16))/root.height);$('stage').style.transform=`scale(${scale})`;$('stage-wrap').style.width=root.width*scale+'px';$('stage-wrap').style.height=root.height*scale+'px';}

function renderComposer(){
  const box=document.querySelector('[data-composer]');if(!box)return;box.classList.add('demo-composer');box.replaceChildren();
  const input=document.createElement('textarea');input.placeholder='发送消息…';input.setAttribute('aria-label','消息');input.value=state.draft;input.oninput=()=>{state.draft=input.value;send.disabled=!input.value.trim();};
  const send=document.createElement('button');send.type='button';send.className='send-message';send.textContent='↑';send.setAttribute('aria-label','发送');send.disabled=!state.draft.trim();send.onclick=submitMessage;
  input.onkeydown=e=>{if(e.key==='Enter'&&!e.shiftKey&&!e.isComposing){e.preventDefault();submitMessage();}};
  box.append(input,send);
  if(state.quote){const quote=document.createElement('div');quote.className='quote-strip';const text=document.createElement('span');text.textContent='引用 · '+state.quote.text.replaceAll('\n',' ');const remove=document.createElement('button');remove.type='button';remove.textContent='×';remove.setAttribute('aria-label','取消引用');remove.onclick=()=>{state.quote=null;renderComposer();};quote.append(text,remove);box.append(quote);document.querySelectorAll('.text-layer').forEach(el=>{if(el.textContent==='正在补充接管步骤')el.parentElement.style.visibility='hidden';});}
  else document.querySelectorAll('.text-layer').forEach(el=>{if(el.textContent==='正在补充接管步骤')el.parentElement.style.visibility='visible';});
}
function submitMessage(){if(!state.draft.trim())return;state.extra.push((state.quote?'「'+state.quote.text+'」\n':'')+state.draft.trim());state.draft='';state.quote=null;state.statuses[state.activeBot]='working';render();toast('已发送');}
function toast(text){clearTimeout(toastTimer);$('toast').textContent=text;$('toast').hidden=false;toastTimer=setTimeout(()=>$('toast').hidden=true,1900);}

function closeMenu(restore=true){
  document.querySelectorAll('.context-menu,.menu-scrim,.action-sheet').forEach(n=>n.remove());
  document.querySelectorAll('.menu-target').forEach(n=>n.classList.remove('menu-target'));
  openContext=null;if(restore&&focusReturn?.isConnected)focusReturn.focus({preventScroll:true});
}
function openMenu(target,x,y){
  closeMenu(false);focusReturn=target;const meta=target.contextMeta;openContext=meta;target.classList.add('menu-target');
  let actions=meta.kind==='bot'?BOT_ACTIONS.map(a=>({...a})):messageActions(meta.role,{busy:botStatus(state.activeBot)!=='idle'}).map(a=>({...a,hint:a.id==='retry'&&a.disabled?statusLabel(state.activeBot):a.hint}));
  if(meta.kind==='bot')actions=actions.map(a=>({...a,label:a.id==='pin'&&state.pinned.has(meta.key)?'取消置顶':a.label,disabled:a.id==='delete'&&botStatus(meta.key)!=='idle',hint:a.id==='delete'&&botStatus(meta.key)!=='idle'?statusLabel(meta.key):''}));
  const popup=document.createElement('div');popup.className=isMobile()?'action-sheet':'context-menu';popup.setAttribute('role','menu');popup.setAttribute('aria-label',meta.kind==='bot'?'Bot 操作':'消息操作');
  if(isMobile()){
    const scrim=document.createElement('div');scrim.className='menu-scrim';scrim.onclick=()=>closeMenu();$('stage').append(scrim);
    const handle=document.createElement('div');handle.className='sheet-handle';const title=document.createElement('div');title.className='sheet-title';title.textContent=meta.kind==='bot'?currentName(meta.key):'消息';popup.append(handle,title);
  }
  for(const action of actions){
    if(action.separator){const line=document.createElement('div');line.className='menu-separator';line.setAttribute('role','separator');popup.append(line);continue;}
    const b=document.createElement('button');b.type='button';b.dataset.action=action.id;b.className='menu-action'+(action.danger?' danger':'');b.setAttribute('role','menuitem');b.disabled=!!action.disabled;
    b.innerHTML=svgIcon(action.icon);const label=document.createElement('span');label.textContent=action.label;b.append(label);
    if(action.hint){const hint=document.createElement('span');hint.className='hint';hint.textContent=action.hint;b.append(hint);}
    b.onclick=()=>{closeMenu(false);runAction(action.id,meta);};popup.append(b);
  }
  (isMobile()?$('stage'):document.body).append(popup);
  if(!isMobile()){const r=popup.getBoundingClientRect();popup.style.left=Math.max(8,Math.min(x,innerWidth-r.width-8))+'px';popup.style.top=Math.max(8,Math.min(y,innerHeight-r.height-8))+'px';}
  popup.addEventListener('keydown',e=>{
    const buttons=[...popup.querySelectorAll('button:not(:disabled)')],at=buttons.indexOf(document.activeElement);let next;
    if(e.key==='ArrowDown')next=(at+1)%buttons.length;if(e.key==='ArrowUp')next=(at-1+buttons.length)%buttons.length;if(e.key==='Home')next=0;if(e.key==='End')next=buttons.length-1;
    if(next!==undefined){e.preventDefault();buttons[next].focus();}
    if(e.key==='Escape'||e.key==='Tab'){if(e.key==='Escape'){e.preventDefault();e.stopPropagation();}closeMenu();}
  });
  popup.querySelector('button:not(:disabled)')?.focus({preventScroll:true});
}
async function runAction(id,meta){
  if(meta.kind==='bot'){
    if(id==='pin'){state.pinned.has(meta.key)?state.pinned.delete(meta.key):state.pinned.add(meta.key);persistBots();render();toast(state.pinned.has(meta.key)?'已置顶':'已取消置顶');return;}
    if(id==='rename'){renameDialog(meta.key);return;}
    if(['workspace','settings','routines'].includes(id)){navigate({workspace:'03-files',settings:'06-bot-settings',routines:'05-routines'}[id]);return;}
  }
  if(id==='copy'||id==='markdown'){
    try{await navigator.clipboard.writeText(meta.text);toast('已复制');}catch{const d=$('action-dialog');d.replaceChildren();const title=document.createElement('h2');title.textContent='复制文本';const input=document.createElement('textarea');input.value=meta.text;input.style.width='100%';const close=document.createElement('button');close.textContent='关闭';close.onclick=()=>d.close();d.append(title,input,close);d.showModal();input.select();}return;
  }
  if(id==='quote'||id==='edit'){
    state.quote=id==='quote'?meta:null;if(id==='edit')state.draft=meta.text;renderComposer();document.querySelector('.demo-composer textarea')?.focus();return;
  }
  if(id==='delete')deleteDialog(meta);
  if(id==='retry'){state.statuses[state.activeBot]='working';render();toast('正在重新生成');}
}
function renameDialog(key){
  const dialog=$('action-dialog');dialog.className='';dialog.replaceChildren();const form=document.createElement('form');
  const title=document.createElement('h2');title.textContent='重命名 Bot';const label=document.createElement('label');label.className='dialog-label';label.htmlFor='bot-name';label.textContent='名称';const input=document.createElement('input');input.id='bot-name';input.className='dialog-input';input.value=currentName(key);input.required=true;input.maxLength=32;
  const actions=dialogActions('保存',()=>{if(!input.value.trim()){input.setCustomValidity('请输入名称');input.reportValidity();return;}state.names[key]=input.value.trim();persistBots();dialog.close();render();toast('已重命名');},false);
  input.oninput=()=>input.setCustomValidity('');form.onsubmit=e=>{e.preventDefault();actions.lastElementChild.click();};form.append(title,label,input,actions);dialog.append(form);dialog.showModal();input.select();
}
function dialogActions(label,submit,danger=true){const actions=document.createElement('div');actions.className='dialog-actions';const cancel=document.createElement('button');cancel.type='button';cancel.textContent='取消';cancel.onclick=()=>$('action-dialog').close();const confirm=document.createElement('button');confirm.type='button';confirm.textContent=label;confirm.className=danger?'danger':'primary';confirm.onclick=submit;actions.append(cancel,confirm);return actions;}
function deleteDialog(meta){
  const dialog=$('action-dialog');dialog.className='';dialog.replaceChildren();const title=document.createElement('h2');title.textContent=meta.kind==='bot'?`删除「${currentName(meta.key)}」？`:'删除这条消息？';const text=document.createElement('p');text.textContent=meta.kind==='bot'?'对话和工作区文件也会删除。\n此操作无法撤销。':'只删除这条消息，已保存的文件保留。\n此操作无法撤销。';
  dialog.append(title,text,dialogActions('删除',()=>{if(meta.kind==='bot'){state.deletedBots.add(meta.key);if(state.activeBot===meta.key)state.activeBot='研究助手';persistBots();}else state.deletedMessages.add(meta.id);dialog.close();render();toast(meta.kind==='bot'?'已删除 Bot':'已删除消息');}));dialog.showModal();dialog.querySelector('button')?.focus();
}
function openCreateDialog(initial={}){
  closeMenu(false);const dialog=$('action-dialog');dialog.replaceChildren();dialog.className='appearance-dialog';dialog.setAttribute('aria-labelledby','create-bot-title');
  const appearance=normalizeAppearance(initial);let activeTab=initial.tab||'shape';
  const form=document.createElement('form');form.id='create-bot-form';
  const title=document.createElement('h2');title.id='create-bot-title';title.textContent='新建 Bot';
  const close=document.createElement('button');close.type='button';close.className='create-close';close.textContent='×';close.setAttribute('aria-label','关闭新建 Bot');close.onclick=()=>dialog.close();
  const hero=document.createElement('div');hero.className='appearance-hero';
  const avatar=document.createElement('div');avatar.className='bot-creature';avatar.id='creation-avatar';
  const motionLabel=document.createElement('label');motionLabel.className='preview-state-label';motionLabel.textContent='预览状态';
  const motion=document.createElement('select');motion.className='preview-state-select';motion.setAttribute('aria-label','预览状态');for(const option of BOT_STATES){const o=document.createElement('option');o.value=option.id;o.textContent=option.name;motion.append(o);}motion.value='working';motionLabel.append(motion);
  const effects=document.createElement('fieldset');effects.className='effect-fieldset';const effectLegend=document.createElement('legend');effectLegend.textContent='效果';effects.append(effectLegend);const effectOptions=document.createElement('div');effectOptions.className='effect-options';
  for(const effect of BOT_EFFECTS){const label=document.createElement('label');const radio=document.createElement('input');radio.type='radio';radio.name='bot-effect';radio.value=effect.id;radio.checked=effect.id===appearance.style;radio.setAttribute('aria-label',effect.name);radio.onchange=()=>{appearance.style=effect.id;updatePreview();};const caption=document.createElement('span');caption.textContent=effect.name;label.append(radio,caption);effectOptions.append(label);}effects.append(effectOptions);hero.append(avatar,motionLabel,effects);
  function fieldset(legend,className){const f=document.createElement('fieldset');f.className='appearance-fieldset '+className;const l=document.createElement('legend');l.textContent=legend;f.append(l);return f;}
  const colorGroup=fieldset('颜色','color-fieldset'),colors=document.createElement('div');colors.className='color-options';
  const shapeGroup=fieldset('形状与眼神','shape-fieldset visual-fieldset'),shapes=document.createElement('div');shapes.className='shape-options';shapes.id='bot-visual-options';shapeGroup.setAttribute('aria-label','形状与眼神');
  const heading=document.createElement('div');heading.className='visual-heading';const tabs=document.createElement('div');tabs.className='visual-tabs';tabs.setAttribute('role','tablist');tabs.setAttribute('aria-label','外观选项');const tabButtons=[];
  for(const [id,label]of [['shape','形状'],['eyes','眼神']]){const button=document.createElement('button');button.type='button';button.id='appearance-tab-'+id;button.textContent=label;button.setAttribute('role','tab');button.setAttribute('aria-controls','bot-visual-options');button.onclick=()=>{activeTab=id;renderOptions();};tabs.append(button);tabButtons.push({id,button});}
  const eyeControls=document.createElement('div');eyeControls.className='eye-controls';const selectedEye=document.createElement('span');selectedEye.className='selected-eye';selectedEye.setAttribute('aria-live','polite');
  const random=document.createElement('button');random.type='button';random.className='random-eyes';random.textContent='↻';random.title='随机眼神';random.setAttribute('aria-label','随机眼神');random.onclick=()=>{const options=BOT_EYES.filter(e=>e.id!==appearance.eyes);appearance.eyes=options[Math.floor(Math.random()*options.length)].id;renderOptions();};
  const followLabel=document.createElement('label');followLabel.className='follow-state';const follow=document.createElement('input');follow.type='checkbox';follow.setAttribute('role','switch');follow.setAttribute('aria-label','表情跟随状态');follow.checked=appearance.followState;follow.onchange=()=>{appearance.followState=follow.checked;updatePreview();};const switchTrack=document.createElement('span');switchTrack.className='switch-track';switchTrack.setAttribute('aria-hidden','true');const followText=document.createElement('span');followText.textContent='随状态';followLabel.append(follow,switchTrack,followText);eyeControls.append(selectedEye,random,followLabel);heading.append(tabs,eyeControls);
  function updatePreview(){setCreature(avatar,appearance,motion.value);selectedEye.textContent=BOT_EYES.find(e=>e.id===appearance.eyes).name;for(const thumb of shapes.querySelectorAll('.bot-creature')){const sample={...appearance,[thumb.dataset.kind]:thumb.dataset.option};setCreature(thumb,sample,'idle');thumb.dataset.static='true';}}
  function renderOptions(){shapes.replaceChildren();shapes.classList.toggle('eye-options',activeTab==='eyes');for(const {id,button}of tabButtons){button.setAttribute('aria-selected',String(id===activeTab));button.tabIndex=id===activeTab?0:-1;}eyeControls.hidden=activeTab!=='eyes';shapes.setAttribute('role','tabpanel');shapes.setAttribute('aria-labelledby','appearance-tab-'+activeTab);const property=activeTab==='shape'?'shape':'eyes';for(const option of property==='shape'?BOT_SHAPES:BOT_EYES){const label=document.createElement('label');label.className='shape-choice'+(property==='eyes'?' eye-choice':'');label.title=option.name;const radio=document.createElement('input');radio.type='radio';radio.name='bot-'+property;radio.value=option.id;radio.checked=option.id===appearance[property];radio.setAttribute('aria-label',option.name);radio.onchange=()=>{appearance[property]=option.id;updatePreview();};const thumb=document.createElement('span');thumb.className='bot-creature';thumb.dataset.option=option.id;thumb.dataset.kind=property;label.append(radio,thumb);if(property==='shape'){const name=document.createElement('span');name.textContent=option.name;label.append(name);}shapes.append(label);}updatePreview();}
  tabs.onkeydown=e=>{if(['ArrowLeft','ArrowRight','Home','End'].includes(e.key)){e.preventDefault();activeTab=e.key==='Home'?'shape':e.key==='End'?'eyes':activeTab==='shape'?'eyes':'shape';renderOptions();tabButtons.find(t=>t.id===activeTab).button.focus();}};
  for(const c of BOT_COLORS){const label=document.createElement('label');label.className='color-choice';label.title=c.name;const radio=document.createElement('input');radio.type='radio';radio.name='bot-color';radio.value=c.id;radio.checked=c.id===appearance.color;radio.setAttribute('aria-label',c.name);radio.onchange=()=>{appearance.color=c.id;updatePreview();};const swatch=document.createElement('span');swatch.className='color-swatch';swatch.style.setProperty('--swatch',c.hex);label.append(radio,swatch);colors.append(label);}colorGroup.append(colors);
  shapeGroup.append(heading,shapes);renderOptions();
  motion.onchange=updatePreview;
  const nameLabel=document.createElement('label');nameLabel.htmlFor='create-bot-name';nameLabel.className='dialog-label create-name-label';nameLabel.textContent='名称';const name=document.createElement('input');name.id='create-bot-name';name.className='dialog-input create-name-input';name.required=true;name.maxLength=32;name.placeholder='例如：研究助手';name.autocomplete='off';
  const roleLabel=document.createElement('label');roleLabel.htmlFor='create-bot-role';roleLabel.className='dialog-label create-role-label';roleLabel.textContent='分工';const role=document.createElement('textarea');role.id='create-bot-role';role.className='dialog-input create-role-input';role.maxLength=1200;role.placeholder='例如：核对资料并附来源链接';
  const note=document.createElement('p');note.className='role-note';note.textContent='分工会发送给模型，请勿填写密钥。';
  const actions=dialogActions('创建 Bot',()=>form.requestSubmit(),false);actions.classList.add('create-actions');
  form.onsubmit=async e=>{e.preventDefault();if(!name.value.trim()){name.setCustomValidity('请输入名称');name.reportValidity();return;}const key='new-'+crypto.randomUUID();state.newBots.push({key,name:name.value.trim(),role:role.value.trim(),appearance:normalizeAppearance(appearance)});state.activeBot=key;state.statuses[key]='idle';state.extra=[];state.draft='';state.quote=null;persistBots();dialog.close();await showScene(isMobile()?'m01-bots':'01-conversation');toast('已创建 Bot');};name.oninput=()=>name.setCustomValidity('');
  form.append(title,hero,colorGroup,shapeGroup,nameLabel,name,roleLabel,role,note,actions);dialog.append(form,close);updatePreview();dialog.showModal();
}
function navigate(id){if(params.get('embed')==='1')parent.postMessage({type:'bothub-preview-navigate',screen:id},location.origin);else location.href='index.html?v=6&screen='+id;}
document.addEventListener('contextmenu',e=>{const target=e.target.closest('[data-context]');if(!target)return;e.preventDefault();openMenu(target,e.clientX,e.clientY);});
document.addEventListener('pointerdown',e=>{
  if(openContext&&!e.target.closest('.context-menu,.action-sheet')&&e.button!==2)closeMenu(false);
  const target=e.target.closest('[data-context]');if(!target||e.pointerType!=='touch')return;
  clearTimeout(press?.timer);press={target,x:e.clientX,y:e.clientY,timer:setTimeout(()=>{longPressClick={pointerId:e.pointerId,x:e.clientX,y:e.clientY,until:Date.now()+1000};openMenu(target,e.clientX,e.clientY);press=null;},500)};
});
// A long press can synthesize a click at the release point after the sheet opens.
document.addEventListener('click',e=>{
  if(!longPressClick)return;
  const samePointer=e.pointerId===longPressClick.pointerId;
  const legacyPointer=(!('pointerId' in e)||e.pointerId<0)&&Math.hypot(e.clientX-longPressClick.x,e.clientY-longPressClick.y)<12;
  if(Date.now()<longPressClick.until&&(samePointer||legacyPointer)){e.preventDefault();e.stopImmediatePropagation();}
  longPressClick=null;
},true);
document.addEventListener('pointermove',e=>{if(press&&Math.hypot(e.clientX-press.x,e.clientY-press.y)>10){clearTimeout(press.timer);press=null;}});
for(const event of ['pointerup','pointercancel'])document.addEventListener(event,()=>{clearTimeout(press?.timer);press=null;});
document.addEventListener('keydown',e=>{
  if((e.key==='ContextMenu'||e.shiftKey&&e.key==='F10')&&document.activeElement?.matches('[data-context]')){e.preventDefault();const r=document.activeElement.getBoundingClientRect();openMenu(document.activeElement,r.left+16,r.bottom+4);}
  if(e.key==='Escape'&&!$('action-dialog').open){if(openContext){e.preventDefault();closeMenu();}else if(params.get('embed')==='1')parent.postMessage({type:'bothub-preview-close'},location.origin);}
});
window.addEventListener('blur',()=>closeMenu(false));window.addEventListener('resize',()=>{closeMenu(false);fit();});
document.addEventListener('scroll',()=>{if(openContext&&!isMobile())closeMenu(false);},true);
document.querySelectorAll('[data-scene]').forEach(b=>b.onclick=()=>showScene(b.dataset.scene));
$('reset').onclick=()=>{closeMenu(false);state.names={};state.pinned.clear();state.deletedBots.clear();state.deletedMessages.clear();state.extra=[];state.draft='';state.quote=null;state.newBots=[];state.activeBot='研究助手';state.statuses={};try{localStorage.removeItem('bothub-avatar-preview-v7');}catch{}render();};
$('create-bot-shortcut').onclick=()=>openCreateDialog();
$('bot-status').onchange=e=>{if(scene==='18-eye-system')systemState=e.target.value;else state.statuses[state.activeBot]=e.target.value;render();};
document.addEventListener('visibilitychange',()=>document.documentElement.classList.toggle('window-hidden',document.hidden));
$('action-dialog').addEventListener('close',()=>{if(focusReturn?.isConnected)focusReturn.focus({preventScroll:true});});
showScene(scene).catch(error=>{$('viewport').textContent=error.message;});
