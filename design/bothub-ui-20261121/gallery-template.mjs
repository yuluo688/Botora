export function galleryHtml(nodes){
  const screens=nodes.filter(n=>n.id!=='00-overview');
  const cards=screens.map(n=>`<button class="card ${n.width===390?'mobile':''}" onclick="openScreen('${n.id}')"><img src="compact/previews/${n.id}.png?v=10" alt="${n.name}"><span>${n.name}</span></button>`).join('');
  return `<!doctype html>
<html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>BotHub 界面预览</title>
<style>
*{box-sizing:border-box}[hidden]{display:none!important}body{margin:0;background:#101214;color:#eceee9;font:12px/1.65 Inter,"Microsoft YaHei",sans-serif}header{padding:22px 28px 18px;border-bottom:1px solid #27292c;display:flex;align-items:center;gap:24px}header div{flex:1}h1{font-size:20px;font-weight:600;margin:5px 0}p{margin:0;color:#95999f}a{color:#bedf9c;text-decoration:none}main{padding:22px 28px;display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:16px}.card{appearance:none;border:1px solid #282b2e;border-radius:7px;background:#191b1e;color:inherit;padding:0;text-align:left;cursor:pointer;overflow:hidden}.card img{display:block;width:100%;aspect-ratio:1.6;object-fit:contain;background:#111214}.card.mobile img{padding:10px}.card span{display:block;padding:9px 12px;font:inherit;font-size:11px}.card:hover{border-color:#bedf9c}dialog{background:#151618;border:1px solid #34383b;border-radius:9px;padding:0;width:calc(100vw - 64px);max-width:1200px;color:inherit}dialog.full-browser{width:100vw;height:100dvh;max-width:none;max-height:none;margin:0;border:0;border-radius:0}dialog.full-browser #full{height:calc(100dvh - 34px);max-height:none}dialog.full-browser .toolbar{height:34px;padding:3px 10px}dialog.live-preview{max-width:1500px;height:calc(100dvh - 64px)}dialog::backdrop{background:#000c}.toolbar{display:flex;gap:10px;align-items:center;padding:10px 14px;background:#111214;height:46px}.toolbar span{flex:1;font-size:11px}.toolbar button{color:#cdd0cb;border:1px solid #303337;background:#202226;border-radius:5px;padding:5px 10px;cursor:pointer}#full{display:block;width:100%;max-height:calc(100vh - 110px);object-fit:contain}#interactive{display:block;width:100%;height:calc(100% - 46px);border:0}footer{padding:5px 28px 24px;color:#747a80;font-size:10px}@media(max-width:1050px){main{grid-template-columns:repeat(3,minmax(0,1fr))}}@media(max-width:760px){main{grid-template-columns:repeat(2,minmax(0,1fr));padding:16px}header{padding:20px 16px;gap:12px}}@media(max-width:460px){main{grid-template-columns:1fr}dialog.live-preview{width:100vw;height:100dvh;max-height:none;margin:0;border:0;border-radius:0}}
</style>
<header><div><h1>BotHub 界面预览</h1><p>右键菜单 · 外观选择 · 状态动效</p></div><a href="interaction.html?scene=01-conversation">交互预览 ↗</a><a href="previews/final/01-conversation.png" target="_blank">上一版 ↗</a></header>
<main>${cards}</main><footer>示例数据</footer>
<dialog id="viewer"><div class="toolbar"><button onclick="move(-1)" aria-label="上一页">←</button><span id="title"></span><button onclick="move(1)" aria-label="下一页">→</button><button onclick="viewer.close()">关闭</button></div><img id="full" alt="设计稿"><iframe id="interactive" title="BotHub 交互预览" hidden></iframe></dialog>
<script>
const screens=${JSON.stringify(screens)};
let at=0;
const viewer=document.getElementById('viewer');
function openScreen(id){const index=screens.findIndex(s=>s.id===id);if(index<0)return;at=index;draw();if(!viewer.open)viewer.showModal()}
function draw(){
 const id=screens[at].id,live=['01-conversation','m01-bots','m02-chat','08-new-bot','m07-new-bot','17-flat-eyes','18-eye-system'].includes(id);
 viewer.classList.toggle('full-browser',['02-takeover','m04-takeover'].includes(id));
 viewer.classList.toggle('live-preview',live);
 document.getElementById('title').textContent=screens[at].name;
 const full=document.getElementById('full'),frame=document.getElementById('interactive');full.hidden=live;frame.hidden=!live;
 if(live)frame.src='interaction.html?embed=1&scene='+id;else{frame.removeAttribute('src');full.src='compact/previews/'+id+'.png?v=10'}
}
function move(n){at=(at+n+screens.length)%screens.length;draw()}
document.addEventListener('keydown',e=>{if(viewer.open){if(e.key==='ArrowRight')move(1);if(e.key==='ArrowLeft')move(-1)}});
window.addEventListener('message',e=>{if(e.origin!==location.origin||e.source!==document.getElementById('interactive').contentWindow)return;if(e.data?.type==='bothub-preview-navigate')openScreen(e.data.screen);if(e.data?.type==='bothub-preview-close')viewer.close()});
viewer.addEventListener('close',()=>document.getElementById('interactive').removeAttribute('src'));
const first=new URLSearchParams(location.search).get('screen');if(screens.some(s=>s.id===first))openScreen(first);
</script></html>`;
}
