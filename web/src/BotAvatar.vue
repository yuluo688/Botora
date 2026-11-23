<script setup>
import { computed, onMounted, onBeforeUnmount, ref } from 'vue'
import { normalizeAppearance, creatureSVG, resolveEyes } from './botAppearance.js'
import './avatar-motion.css'
const props=defineProps({id:String,appearance:Object,state:String,static:Boolean})
const root=ref(null),offscreen=ref(false),hidden=ref(document.hidden)
const appearance=computed(()=>normalizeAppearance(props.appearance))
const motion=computed(()=>({running:'working',queued:'waiting',waiting_user:'waiting',pausing:'paused',manual:'paused',succeeded:'success',failed:'error',cancelled:'paused',interrupted:'error'}[props.state]||props.state||'idle'))
const drawing=computed(()=>creatureSVG(appearance.value,{state:motion.value}))
const syncVisibility=()=>hidden.value=document.hidden
let observer
onMounted(()=>{document.addEventListener('visibilitychange',syncVisibility);observer=new IntersectionObserver(([entry])=>offscreen.value=!entry.isIntersecting);observer.observe(root.value)})
onBeforeUnmount(()=>{observer?.disconnect();document.removeEventListener('visibilitychange',syncVisibility)})
</script>

<template>
  <span ref="root" class="bot-avatar bot-creature" :data-state="motion" :data-static="static" :data-offscreen="offscreen||hidden" :data-color="appearance.color" :data-shape="appearance.shape" :data-follow-state="appearance.followState" :data-effect="appearance.style" :data-eyes="appearance.eyes" :data-expression="resolveEyes(appearance.eyes,motion,appearance.followState)" :style="{'--blink-delay': `-${(Number(id?.slice(1)||1)%17)/3}s`}" aria-hidden="true" v-html="drawing" />
</template>
