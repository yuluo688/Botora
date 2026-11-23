<script>
import {h,computed} from 'vue'

// Text nodes are escaped by Vue. Raw HTML and arbitrary URL schemes are never
// interpreted; copying still uses the original Markdown message.
function inline(text){return text.split(/(`[^`]+`|\*\*[^*]+\*\*|\[[^\]]+\]\([^\s)]+\))/g).filter(Boolean).map((part,i)=>{
 if(part.startsWith('`')&&part.endsWith('`'))return h('code',{key:i},part.slice(1,-1))
 if(part.startsWith('**')&&part.endsWith('**'))return h('strong',{key:i},part.slice(2,-2))
 const link=part.match(/^\[([^\]]+)\]\(([^)]+)\)$/)
 if(link&&/^https?:\/\//i.test(link[2]))return h('a',{key:i,href:link[2],target:'_blank',rel:'noreferrer noopener'},link[1])
 return part
})}
function blocks(text){const lines=(text||'').replace(/\r\n?/g,'\n').split('\n'),result=[];let i=0
 while(i<lines.length){const line=lines[i];if(!line.trim()){i++;continue}
  if(line.startsWith('```')){const code=[];i++;while(i<lines.length&&!lines[i].startsWith('```'))code.push(lines[i++]);i++;result.push(h('pre',h('code',code.join('\n'))));continue}
  const heading=line.match(/^(#{1,6})\s+(.+)$/);if(heading){result.push(h('h'+Math.min(heading[1].length+1,6),inline(heading[2])));i++;continue}
  if(/^\s*[-*]\s/.test(line)){const list=[];while(i<lines.length&&/^\s*[-*]\s/.test(lines[i]))list.push(h('li',inline(lines[i++].replace(/^\s*[-*]\s/,''))));result.push(h('ul',list));continue}
  if(/^\d+\.\s/.test(line)){const list=[];while(i<lines.length&&/^\d+\.\s/.test(lines[i]))list.push(h('li',inline(lines[i++].replace(/^\d+\.\s/,''))));result.push(h('ol',list));continue}
  if(/^>\s?/.test(line)){result.push(h('blockquote',inline(line.replace(/^>\s?/,''))));i++;continue}
  const paragraph=[];while(i<lines.length&&lines[i].trim()&&!/^(```|#{1,6}\s|[-*]\s|\d+\.\s|>\s)/.test(lines[i]))paragraph.push(lines[i++]);if(!paragraph.length)paragraph.push(lines[i++]);result.push(h('p',inline(paragraph.join('\n'))))
 }return result}
export default {props:{text:String},setup(props){const content=computed(()=>blocks(props.text));return()=>h('div',{class:'markdown-text'},content.value)}}
</script>
