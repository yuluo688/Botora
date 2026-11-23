<script setup>
import {nextTick,onMounted,onBeforeUnmount,ref,watch} from 'vue'
import Icon from './Icon.vue'
const props=defineProps({menu:Object})
const emit=defineEmits(['close','action'])
const root=ref(null),position=ref({})
const mobile=matchMedia('(max-width:600px)').matches
const previous=document.activeElement
function outside(e){if(!root.value?.contains(e.target))emit('close')}
function key(e){const buttons=[...root.value.querySelectorAll('button:not(:disabled)')],at=buttons.indexOf(document.activeElement);let index
 if(e.key==='ArrowDown')index=(at+1)%buttons.length
 if(e.key==='ArrowUp')index=(at-1+buttons.length)%buttons.length
 if(e.key==='Home')index=0;if(e.key==='End')index=buttons.length-1
 if(index!==undefined){e.preventDefault();buttons[index]?.focus()}
 if(e.key==='Escape'||e.key==='Tab'){e.preventDefault();emit('close');previous?.focus()}}
async function layout(){await nextTick();if(!root.value)return;const r=root.value.getBoundingClientRect();if(!mobile)position.value={left:Math.max(8,Math.min(props.menu.x,innerWidth-r.width-8))+'px',top:Math.max(8,Math.min(props.menu.y,innerHeight-r.height-8))+'px'};root.value.querySelector('button:not(:disabled)')?.focus()}
onMounted(()=>{layout();document.addEventListener('pointerdown',outside);window.addEventListener('blur',outside);window.addEventListener('resize',outside)})
watch(()=>props.menu,layout)
onBeforeUnmount(()=>{document.removeEventListener('pointerdown',outside);window.removeEventListener('blur',outside);window.removeEventListener('resize',outside)})
</script>
<template><Teleport to="body"><div v-if="mobile" class="menu-scrim" @click="emit('close')"/><div ref="root" class="context-menu" :class="{'action-sheet':mobile}" :style="position" role="menu" :aria-label="menu.title" @keydown="key"><div v-if="mobile" class="sheet-heading">{{menu.title}}</div><template v-for="(item,index) in menu.items" :key="index"><div v-if="item.separator" class="menu-separator" role="separator"/><button v-else type="button" role="menuitem" :class="{danger:item.danger}" :disabled="item.disabled" @click="emit('action',item.id);emit('close')"><Icon :name="item.icon" :size="14"/><span>{{item.label}}</span><small v-if="item.hint">{{item.hint}}</small></button></template></div></Teleport></template>
