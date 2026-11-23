import {ref,onBeforeUnmount} from 'vue'
export function useContextMenu(){
 const menu=ref(null);let press=null,suppressedUntil=0,suppressedPointer=null
 function open(event,items,title,data){event.preventDefault();const r=event.currentTarget.getBoundingClientRect();menu.value={x:event.clientX||r.left+16,y:event.clientY||r.bottom+4,items,title,data}}
 function keyboard(event,items,title,data){if(event.key==='ContextMenu'||event.shiftKey&&event.key==='F10')open(event,items,title,data)}
 function start(event,items,title,data){if(event.pointerType!=='touch')return;cancel();const target=event.currentTarget,x=event.clientX,y=event.clientY;press={x,y,timer:setTimeout(()=>{const r=target.getBoundingClientRect();menu.value={x:r.left,y:r.bottom,items,title,data};suppressedUntil=Date.now()+700;suppressedPointer={id:event.pointerId,x,y};press=null},500)}}
 function cancel(){clearTimeout(press?.timer);press=null}
 function move(event){if(press&&Math.hypot(event.clientX-press.x,event.clientY-press.y)>10)cancel()}
 function click(event){if(Date.now()<suppressedUntil){event.preventDefault();event.stopImmediatePropagation();return false}return true}
 function suppressRelease(event){if(Date.now()<suppressedUntil&&suppressedPointer&&(event.pointerId===suppressedPointer.id||event.pointerId<0&&Math.hypot(event.clientX-suppressedPointer.x,event.clientY-suppressedPointer.y)<12)){event.preventDefault();event.stopImmediatePropagation();suppressedUntil=0;suppressedPointer=null}}
 document.addEventListener('click',suppressRelease,true)
 onBeforeUnmount(()=>{cancel();document.removeEventListener('click',suppressRelease,true)})
 return {menu,open,keyboard,start,cancel,move,click}
}
