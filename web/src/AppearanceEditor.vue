<script setup>
import { computed,ref } from 'vue'
import BotAvatar from './BotAvatar.vue'
import {BOT_COLORS,BOT_SHAPES,BOT_EYES,BOT_EFFECTS,BOT_STATES,normalizeAppearance} from './botAppearance.js'
const props=defineProps({modelValue:Object,disabled:Boolean})
const emit=defineEmits(['update:modelValue'])
const tab=ref('shape'),preview=ref('working')
const appearance=computed(()=>normalizeAppearance(props.modelValue))
const selectedName=computed(()=>BOT_EYES.find(e=>e.id===appearance.value.eyes)?.name)
function update(key,value){emit('update:modelValue',{...appearance.value,[key]:value})}
function random(){const options=BOT_EYES.filter(e=>e.id!==appearance.value.eyes);update('eyes',options[Math.floor(Math.random()*options.length)].id)}
function switchTab(e){if(['ArrowLeft','ArrowRight','Home','End'].includes(e.key)){e.preventDefault();tab.value=e.key==='Home'?'shape':e.key==='End'?'eyes':tab.value==='shape'?'eyes':'shape';e.currentTarget.querySelector(`[data-tab=${tab.value}]`)?.focus()}}
</script>
<template>
 <div class="appearance-editor">
  <div class="appearance-hero">
   <fieldset class="effect-fieldset"><legend>效果</legend><div class="effect-options"><label v-for="effect in BOT_EFFECTS" :key="effect.id"><input type="radio" name="bot-effect" :aria-label="effect.name" :checked="appearance.style===effect.id" :disabled="disabled" @change="update('style',effect.id)"><span>{{effect.name}}</span></label></div></fieldset>
   <BotAvatar :appearance="appearance" :state="preview" />
   <label class="preview-state-label">预览状态<select v-model="preview" aria-label="预览状态"><option v-for="state in BOT_STATES" :key="state.id" :value="state.id">{{state.name}}</option></select></label>
  </div>
  <fieldset class="color-fieldset"><legend>颜色</legend><div class="color-options"><label v-for="color in BOT_COLORS" :key="color.id" class="color-choice" :title="color.name"><input type="radio" name="bot-color" :aria-label="color.name" :checked="appearance.color===color.id" :disabled="disabled" @change="update('color',color.id)"><span class="color-swatch" :style="{'--swatch':color.hex}" /></label></div></fieldset>
  <fieldset class="visual-fieldset"><legend class="sr-only">形状与眼神</legend><div class="visual-heading"><div class="visual-tabs" role="tablist" aria-label="外观选项" @keydown="switchTab"><button v-for="item in [{id:'shape',name:'形状'},{id:'eyes',name:'眼神'}]" :key="item.id" type="button" role="tab" :id="`appearance-${item.id}`" :data-tab="item.id" :aria-selected="tab===item.id" :tabindex="tab===item.id?0:-1" aria-controls="appearance-options" @click="tab=item.id">{{item.name}}</button></div>
   <div v-if="tab==='eyes'" class="eye-controls"><span class="selected-eye" aria-live="polite">{{selectedName}}</span><button type="button" class="random-eyes" aria-label="随机眼神" title="随机眼神" :disabled="disabled" @click="random">↻</button><label class="follow-state"><input type="checkbox" role="switch" aria-label="表情跟随状态" :checked="appearance.followState" :disabled="disabled" @change="update('followState',$event.target.checked)"><span class="switch-track" aria-hidden="true"/><span>随状态</span></label></div>
  </div><div id="appearance-options" class="shape-options" :class="{'eye-options':tab==='eyes'}" role="tabpanel" :aria-labelledby="`appearance-${tab}`">
   <label v-for="item in (tab==='shape'?BOT_SHAPES:BOT_EYES)" :key="item.id" class="shape-choice" :class="{'eye-choice':tab==='eyes'}" :title="item.name"><input type="radio" :name="`bot-${tab}`" :aria-label="item.name" :checked="appearance[tab]===item.id" :disabled="disabled" @change="update(tab,item.id)"><BotAvatar :appearance="{...appearance,[tab]:item.id}" state="idle" static /><span v-if="tab==='shape'">{{item.name}}</span></label>
  </div></fieldset>
 </div>
</template>
