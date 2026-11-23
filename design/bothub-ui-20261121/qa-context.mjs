import fs from 'node:fs/promises';
import assert from 'node:assert/strict';
import path from 'node:path';
import {fileURLToPath} from 'node:url';

const base=path.dirname(fileURLToPath(import.meta.url));
const out=path.join(base,'compact/previews/interactive-qa');await fs.mkdir(out,{recursive:true});
const endpoint='http://127.0.0.1:9223';
const target=await(await fetch(endpoint+'/json/new?about:blank',{method:'PUT'})).json();
const ws=new WebSocket(target.webSocketDebuggerUrl);await new Promise((resolve,reject)=>{ws.onopen=resolve;ws.onerror=reject;});
let serial=0;const pending=new Map(),errors=[],writes=[],checks=[];
ws.onmessage=({data})=>{const msg=JSON.parse(String(data));if(msg.id){const p=pending.get(msg.id);if(p){pending.delete(msg.id);clearTimeout(p.timer);msg.error?p.reject(Error(JSON.stringify(msg.error))):p.resolve(msg.result);}}else if(msg.method==='Runtime.exceptionThrown')errors.push(msg.params.exceptionDetails);else if(msg.method==='Network.requestWillBeSent'&&!['GET','HEAD'].includes(msg.params.request.method))writes.push(msg.params.request);};
const cdp=(method,params={})=>new Promise((resolve,reject)=>{const id=++serial;const timer=setTimeout(()=>{pending.delete(id);reject(Error('CDP timed out: '+method));},10000);pending.set(id,{resolve,reject,timer});ws.send(JSON.stringify({id,method,params}));});
const pause=ms=>new Promise(r=>setTimeout(r,ms));
async function ev(expression){const r=await cdp('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw Error(JSON.stringify(r.exceptionDetails));return r.result.value;}
async function wait(expression){for(let i=0;i<100;i++){if(await ev(expression))return;await pause(40);}throw Error('Condition not reached: '+expression);}
async function point(selector){const p=await ev(`(()=>{const e=document.querySelector(${JSON.stringify(selector)});if(!e)throw Error('Missing selector: '+${JSON.stringify(selector)});e.scrollIntoView({block:'nearest',inline:'nearest'});const r=e.getBoundingClientRect();return {x:r.x+Math.min(r.width/2,40),y:r.y+r.height/2};})()`);return p;}
async function click(selector){const p=await point(selector);await cdp('Input.dispatchMouseEvent',{type:'mousePressed',...p,button:'left',clickCount:1});await cdp('Input.dispatchMouseEvent',{type:'mouseReleased',...p,button:'left',clickCount:1});await pause(30);}
async function right(selector){const p=await point(selector);await cdp('Input.dispatchMouseEvent',{type:'mousePressed',...p,button:'right',clickCount:1});await cdp('Input.dispatchMouseEvent',{type:'mouseReleased',...p,button:'right',clickCount:1});await wait('!!document.querySelector("[role=menu]")');}
async function key(key,code=key,vk=0,modifiers=0){await cdp('Input.dispatchKeyEvent',{type:'keyDown',key,code,windowsVirtualKeyCode:vk,modifiers,...(key==='Enter'?{text:'\r',unmodifiedText:'\r'}:{})});await cdp('Input.dispatchKeyEvent',{type:'keyUp',key,code,windowsVirtualKeyCode:vk,modifiers});await pause(20);}
async function action(id){await click(`[role=menu] [data-action="${id}"]`);}
async function type(selector,value){await ev(`(()=>{const e=document.querySelector(${JSON.stringify(selector)});e.focus();e.select();})()`);await cdp('Input.insertText',{text:value});}
async function screenshot(name){const r=await cdp('Page.captureScreenshot',{format:'png',captureBeyondViewport:false});await fs.writeFile(path.join(out,name+'.png'),Buffer.from(r.data,'base64'));}
const bot='[data-context="bot"][data-target="代码助手"]';
const activeBot='[data-context="bot"][data-target="研究助手"]';
const user='[data-context="message"][data-target="user-brief"]';
const assistant='[data-context="message"][data-target="assistant-summary"]';

try{
  await cdp('Runtime.enable');await cdp('Network.enable');await cdp('Network.setCacheDisabled',{cacheDisabled:true});await cdp('Page.enable');
  await cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
  await cdp('Page.navigate',{url:'http://127.0.0.1:8317/interaction.html?scene=01-conversation'});
  await wait('document.querySelectorAll("[data-context=bot]").length===4');
  await screenshot('desktop-initial');
  await right(bot);
  assert.equal(await ev(`document.querySelector('[data-layer="Compact header"]').textContent.trim()`),'研究助手运行中');
  assert.equal(await ev('document.querySelectorAll("[role=menuitem]").length'),6);
  await screenshot('desktop-bot-menu');checks.push('Bot menu preserves current conversation');
  await key('ArrowDown','ArrowDown',40);await key('Enter','Enter',13);
  await wait('document.querySelector("#action-dialog").open');
  await type('#bot-name','测试代码助手');await click('#action-dialog .primary');
  assert.ok((await ev(`document.querySelector(${JSON.stringify(bot)}).textContent`)).includes('测试代码助手'));checks.push('Keyboard navigation and rename');
  await right(bot);await action('pin');
  assert.ok(await ev(`document.querySelector(${JSON.stringify(bot)}).getBoundingClientRect().y<document.querySelector(${JSON.stringify(activeBot)}).getBoundingClientRect().y`));checks.push('Pin and reorder');
  await right(bot);await key('Escape','Escape',27);assert.equal(await ev('!!document.querySelector("[role=menu]")'),false);checks.push('Escape dismisses menu');
  await ev(`document.querySelector(${JSON.stringify(bot)}).focus()`);await key('F10','F10',121,8);await wait('!!document.querySelector("[role=menu]")');await key('Escape','Escape',27);checks.push('Shift F10 opens menu');
  await right(activeBot);assert.equal(await ev('document.querySelector("[data-action=delete]").disabled'),true);await key('Escape','Escape',27);checks.push('Running Bot delete disabled');
  await right(bot);await action('delete');await wait('document.querySelector("#action-dialog").open');await screenshot('delete-bot-confirm');
  await click('#action-dialog .dialog-actions button:first-child');assert.equal(await ev(`!!document.querySelector(${JSON.stringify(bot)})`),true);
  await right(bot);await action('delete');await click('#action-dialog .danger');assert.equal(await ev(`!!document.querySelector(${JSON.stringify(bot)})`),false);checks.push('Bot deletion confirmation and cancel');
  await click('#reset');await right(user);
  assert.equal(await ev('!!document.querySelector("[data-action=edit]")'),true);assert.equal(await ev('!!document.querySelector("[data-action=retry]")'),false);
  await ev('Object.defineProperty(navigator,"clipboard",{configurable:true,value:{writeText:async text=>{window.copiedText=text;}}})');
  const original=await ev(`document.querySelector(${JSON.stringify(user)}).textContent`);await action('copy');assert.equal(await ev('window.copiedText'),original);checks.push('Copy selected message through clipboard adapter');
  await right(assistant);assert.equal(await ev('document.querySelector("[data-action=retry]").disabled'),true);await screenshot('desktop-message-menu');
  await action('quote');assert.equal(await ev('!!document.querySelector(".quote-strip")'),true);
  assert.equal(await ev(`getComputedStyle(document.querySelector('[data-layer="01 / 对话"]')).visibility`),'visible');
  await type('.demo-composer textarea','请补充来源日期');await key('Enter','Enter',13);
  assert.ok((await ev('document.querySelector(".extra-message").textContent')).includes('请补充来源日期'));assert.equal(await ev('!!document.querySelector(".quote-strip")'),false);checks.push('Assistant menu, quote and send');
  await right(user);await action('edit');assert.equal(await ev('document.querySelector(".demo-composer textarea").value'),original);
  await type('.demo-composer textarea','修改后的示例问题');await key('Enter','Enter',13);
  assert.equal(await ev(`document.querySelector(${JSON.stringify(user)}).textContent`),original);assert.ok((await ev('[...document.querySelectorAll(".extra-message")].map(n=>n.textContent)')).includes('修改后的示例问题'));checks.push('Edit and resend preserves original message');
  assert.equal(await ev('document.querySelectorAll(".extra-message[data-context=message]").length'),2);
  await right('[data-target="extra-1"]');await action('quote');assert.ok((await ev('document.querySelector(".quote-strip").textContent')).includes('修改后的示例问题'));await click('.quote-strip button');checks.push('New messages also have context menus');
  await right(user);await action('delete');assert.ok((await ev('document.querySelector("#action-dialog p").textContent')).includes('已保存的文件保留'));await click('#action-dialog .danger');assert.equal(await ev(`!!document.querySelector(${JSON.stringify(user)})`),false);checks.push('Delete one message with confirmation');
  await click('#reset');
  await ev(`document.querySelector(${JSON.stringify(bot)}).dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true,clientX:1438,clientY:998}))`);
  const bounds=await ev('(()=>{const r=document.querySelector("[role=menu]").getBoundingClientRect();return {right:r.right,bottom:r.bottom,left:r.left,top:r.top}})()');assert.ok(bounds.right<=1432&&bounds.bottom<=992&&bounds.left>=8&&bounds.top>=8);await key('Escape','Escape',27);checks.push('Menu clamps to viewport');
  await cdp('Emulation.setDeviceMetricsOverride',{width:390,height:940,deviceScaleFactor:1,mobile:true});await cdp('Emulation.setTouchEmulationEnabled',{enabled:true,maxTouchPoints:1});
  await click('[data-scene="m01-bots"]');await wait(`document.querySelector('[data-layer="M01 / Bot 列表"]')`);
  let p=await point(bot);await cdp('Input.dispatchTouchEvent',{type:'touchStart',touchPoints:[{...p,id:1}]});await pause(590);await cdp('Input.dispatchTouchEvent',{type:'touchEnd',touchPoints:[]});await wait('!!document.querySelector(".action-sheet")');await screenshot('mobile-bot-sheet');checks.push('Mobile Bot long press');
  await click('.menu-scrim');
  p=await point(bot);await cdp('Input.dispatchTouchEvent',{type:'touchStart',touchPoints:[{...p,id:1}]});await pause(100);await cdp('Input.dispatchTouchEvent',{type:'touchMove',touchPoints:[{x:p.x,y:p.y-45,id:1}]});await pause(530);await cdp('Input.dispatchTouchEvent',{type:'touchEnd',touchPoints:[]});assert.equal(await ev('!!document.querySelector(".action-sheet")'),false);checks.push('Swipe cancels long press');
  await click('[data-scene="m02-chat"]');await wait('!!document.querySelector("[data-context=message]")');p=await point(assistant);await cdp('Input.dispatchTouchEvent',{type:'touchStart',touchPoints:[{...p,id:1}]});await pause(590);await cdp('Input.dispatchTouchEvent',{type:'touchEnd',touchPoints:[]});await wait('!!document.querySelector(".action-sheet")');await screenshot('mobile-message-sheet');checks.push('Mobile message long press');
  await cdp('Emulation.setTouchEmulationEnabled',{enabled:false});await cdp('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
  await cdp('Page.navigate',{url:'http://127.0.0.1:8317/index.html?v=6&screen=01-conversation'});
  await wait('document.querySelector("#interactive")?.contentDocument?.querySelectorAll("[data-context=bot]").length===4');
  assert.equal(await ev('document.querySelector("#full").hidden'),true);
  const ip=await ev(`(()=>{const f=document.querySelector('#interactive'),r=f.getBoundingClientRect(),t=f.contentDocument.querySelector(${JSON.stringify(bot)}).getBoundingClientRect();return {x:r.x+t.x+40,y:r.y+t.y+t.height/2}})()`);
  await cdp('Input.dispatchMouseEvent',{type:'mousePressed',...ip,button:'right',clickCount:1});await cdp('Input.dispatchMouseEvent',{type:'mouseReleased',...ip,button:'right',clickCount:1});
  await wait('!!document.querySelector("#interactive").contentDocument.querySelector("[role=menu]")');await key('Escape','Escape',27);
  assert.equal(await ev('document.querySelector("#viewer").open'),true);checks.push('Gallery iframe and menu Escape isolation');
  await screenshot('gallery-interactive');
  assert.equal(errors.length,0,'Browser runtime errors');assert.equal(writes.length,0,'Preview must not mutate backend data');
  const report={passed:true,checks,consoleErrors:errors,backendWrites:writes,viewports:[[1440,1000],[390,940]],screenshots:out};
  await fs.writeFile(path.join(base,'compact/context-browser-audit.json'),JSON.stringify(report,null,2));console.log(JSON.stringify(report,null,2));
}catch(error){await screenshot('failure').catch(()=>{});console.error(error.stack);console.error(JSON.stringify({checks,errors,writes},null,2));process.exitCode=1;}
finally{for(const p of pending.values())clearTimeout(p.timer);ws.close();}
