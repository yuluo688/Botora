// Keep review copy in one place; retain the original scene sources for comparison.
const replacements = new Map([
  ['正在核对来源…','核对来源中'],
  ['正在核对官方来源…','核对来源中'],
  ['需要你确认文章方向','等待确认文章方向'],
  ['已整理好变更清单','变更清单已生成'],
  ['随时可以开始','空闲'],
  ['对比主流 AI 工作区，重点看持久对话、文件管理和人工接管。\n整理成中文，附上核对过的来源。','对比主流 AI 工作区的对话、文件管理和浏览器接管。\n用中文整理，附来源链接。'],
  ['我会先核对官方资料，再整理出可以继续使用的对比报告。\n报告和来源清单会一起保存在工作区。','已核对 3 个官方来源，正在整理报告。'],
  ['正在整理对比报告','整理对比报告'],
  ['归纳工作区与文件体验','比较对话与文件管理'],
  ['已保存的文件','文件'],
  ['Markdown · 6.8 KB · 打开查看','Markdown · 6.8 KB'],
  ['把人工接管流程单独列一节，方便我落地。','单独列出浏览器接管步骤。'],
  ['好，我会单独整理操作步骤，并标明与文件工作区的关系。','接管步骤会单列为第 3 节。'],
  ['研究助手正在工作，你可以继续补充要求','正在补充接管步骤'],
  ['发送消息，或继续补充这项任务…','发送消息…'],
  ['发送消息或补充要求…','发送消息…'],
  ['继续补充要求…','发送消息…'],
  ['Bot 工作区','工作区'],
  ['最近交付','最近文件'],
  ['人工控制 · Bot 已暂停','人工控制 · Bot 暂停'],
  ['返回对话会保留人工控制','返回对话后仍由你控制'],
  ['交还 Bot 并继续','交还控制并继续'],
  ['交还 Bot','交还控制'],
  ['Workspace research','Workspace docs'],
  ['example.com / research','example.com / docs'],
  ['example.com/research','example.com/docs'],
  ['Persistent work,\nwithout the clutter.','Workspace\nreference'],
  ['Conversations, files and a clear next step.','Browser control · Files · History'],
  ['Context','Browser'],
  ['Continuity','History'],
  ['Journal        Research        About','Guides        API        Settings'],
  ['RESEARCH / PRODUCTIVITY','DOCUMENTATION / WORKSPACE'],
  ['Work that stays\nwhere you left it.','Workspace\nreference'],
  ['Conversations, files and a clear next step.\nReturn to the same work whenever you need.','Browser controls, saved files and conversation history.'],
  ['Context stays useful','Browser control'],
  ['Keep the brief, decisions and sources\nclose to the work in progress.','Take over to pause Bot actions.\nHand back control to resume.'],
  ['Files have a home','Files'],
  ['Name the result. Keep earlier versions.\nStart the next task from a clear record.','Upload, download and create folders.\nText edits are saved as a copy.'],
  ['Continue from here','Conversation history'],
  ['Return to the same workspace with\na clear next step and everything saved.','Messages stay with the selected Bot.\nOpen its conversation to view them.'],
  ['Start with the work.','Control states'],
  ['A short brief, the latest report and the sources behind it.\nA useful place to return to, long after the conversation has moved on.','Manual control pauses browser actions.\nReturning to chat keeps manual control active.'],
  ['支持上传文件、新建目录和保存文本副本。\n已有文件不会被覆盖。','编辑另存副本，不覆盖原文件。'],
  ['AI 工作区体验对比','AI 工作区对比'],
  ['核心结论','对比结果'],
  ['持久对话保存讨论过程，工作文件保存可继续使用的成果。\n两者相互补充，减少从历史消息中反复寻找资料。','对话记录与文件按 Bot 保存。\n接管浏览器后，Bot 暂停操作。'],
  ['01   文件留在固定工作区','01   文件管理'],
  ['用明确的文件名保存报告与来源，下一次可以直接接着做。','支持上传、下载和新建目录；编辑后另存副本。'],
  ['已保存的例程','例程'],
  ['要交办的事','执行内容'],
  ['查看指定公开来源的产品更新，\n整理为带来源链接的中文摘要。','汇总产品更新，附来源链接。'],
  ['服务在线时按计划运行。错过的执行不会补跑。','仅在服务在线时执行，错过不补跑。'],
  ['资料与分工','Bot 资料'],
  ['研究公开资料，交叉核对官方来源，\n以清晰的中文给出带出处的结论。','核对公开资料，用中文整理结论并附来源。'],
  ['只用于这个 Bot 的后续任务。','仅对当前 Bot 生效。'],
  ['分工描述不会改变工具权限。','分工不影响工具权限。'],
  ['所有 Bot 共用此模型。保存后，新领取的任务会使用新配置。','所有 Bot 共用，新任务使用新配置。'],
  ['保存后的密钥不会回显。','密钥保存后不显示。'],
  ['今天，一起完成什么？','新对话'],
  ['调研一份公开资料','调研公开资料'],
  ['整理工作区文件','整理文件'],
  ['帮我比较几个方案','比较方案'],
  ['描述你希望它负责的工作…','例如：核对资料并附来源链接'],
  ['分工会提供给模型，请勿填写密码或密钥。','分工会发送给模型，请勿填写密钥。'],
  ['欢迎回来','登录'],
  ['登录 BotHub','登录'],
  ['首次启动时','首次使用'],
  ['在此设置并确认管理员密码，\n随后配置对话模型即可开始。','设置管理员密码后，配置对话模型。'],
  ['官方资料已核对完。我正在整理报告，\n完成的文件会一起留在工作区。','已核对来源，正在整理报告。'],
  ['一套安静、明确的工作界面','界面规范'],
  ['Compact density · 60 px 顶栏 / 54 px 列表行 / 30–32 px 按钮','布局尺寸 · 60 px 顶栏 / 54 px 列表行 / 30–32 px 按钮'],
  ['把复杂留给 Bot','页面标题示例'],
  ['02   字号与节奏','02   字体'],
  ['03   可编辑的原生组件','03   组件'],
  ['更少的体积，\n更清晰的工作。','BotHub 界面设计'],
  ['参考 Grokbot 与 OpenBot，缩小导航、按钮、头像与卡片。\n正文保持可读，把更多空间留给正在进行的工作。','对话、浏览器、文件与设置。'],
  ['WORKSPACE REDESIGN / 2026.11','UI DESIGN / 2026.11'],
  ['桌面核心场景','桌面界面'],
  ['手机关键流程','手机界面'],
  ['8 个场景','16 个场景'],
  ['M01—M04','M01—M07'],
  ['示例任务与内容用于设计展示。布局对应现有能力；不代表新增多人、频道或平台连接器。','静态设计稿 · 示例数据'],
]);

const redundant = new Set([
  '共享对话模型',
  '对话与工作区会持续保留',
  '浏览器和文件始终属于当前 Bot。',
  '研究助手正在核对资料',
  '文件仅属于研究助手的工作区。',
  'ROUTINES',
  '把每天的重复工作交出去',
  '例程触发后，会在原对话中创建任务并交付结果。',
  '每个 Bot 保留自己的对话、\n偏好、浏览器与文件。',
  '个人 Bot',
  '把目标交给 Bot，随时查看画面、补充要求或接手。',
  '给它一个名字和清晰的分工。',
  '每个 Bot 有独立的对话与工作区',
  '你的 Bot，\n始终有处可继续。',
  '对话 · 浏览器 · 文件\n一项任务，从交办到交付。',
  '自托管 · 单管理员工作区',
  '登录后，继续和你的 Bot 一起工作。',
  'Bot 正在工作',
]);

export function refineCopy(root, screen) {
  const captured=[];
  const capture=(n,path=[])=>{captured.push({node:n,path:[...path,n.name],before:structuredClone({...n,children:undefined})});for(const c of n.children||[])capture(c,[...path,n.name]);};
  capture(root);
  const prune=n=>{
    if(n.children)n.children=n.children.filter(c=>!redundant.has(c.characters)&&!(screen==='m03-workspace'&&c.name==='Workspace note')&&!(screen==='09-sign-in'&&['Left brand area','Workspace illustration'].includes(c.name)));
    for(const c of n.children||[])prune(c);
  };
  prune(root);
  const all=n=>[n,...(n.children||[]).flatMap(all)];
  const find=(parent,name)=>parent.children?.find(n=>n.name===name);
  const header=find(root,'Compact header');
  if(header){header.children=header.children.filter(n=>!(n.type==='TEXT'&&n.y===33));header.children.find(n=>n.type==='TEXT').y=19;}
  if(screen==='01-conversation'){
    for(const n of root.children){if(n.y>=321&&n.y<=680)n.y-=20;}
    const follow=find(root,'Follow-up message');follow.x=810;follow.width=228;follow.children.find(n=>n.type==='TEXT').width=202;
    const panel=find(root,'Compact workspace panel');
    for(const n of panel.children)if(n.y>=446&&n.y<800)n.y-=24;
  }
  if(screen==='05-routines')for(const name of ['Routine list','Create routine form'])find(root,name).y=94;
  if(screen==='08-new-bot'){
    for(const n of root.children)if(n.name.startsWith('Button/'))n.y=368;
    const dialog=find(root,'New Bot dialog');
    dialog.children=dialog.children.filter(n=>n.name!=='Bot avatar');
    dialog.y=267;dialog.height=366;
    for(const [name,y] of [['名称',76],['Field/名称',100],['分工',158],['Field/分工',182],['分工会提供给模型，请勿填写密码或密钥。',270],['Button/创建 Bot',310],['Button/取消',310]])find(dialog,name).y=y;
  }
  if(screen==='09-sign-in'){
    const form=find(root,'Sign-in form');form.x=(1440-form.width)/2;form.y=256;form.height=292;
    for(const [name,y] of [['管理员密码',64],['Password field',92],['Button/登录 BotHub',160],['Setup variant note',216]])find(form,name).y=y;
    const note=find(form,'Setup variant note');note.height=68;
    note.children.find(n=>n.characters?.startsWith('在此设置')).y=37;
  }
  if(screen==='m02-chat')find(root,'Task progress').y=325;
  for(const n of all(root))if(n.type==='TEXT'&&replacements.has(n.characters)){
    n.characters=replacements.get(n.characters);n.name=n.characters.replaceAll('\n',' · ').slice(0,70);
    n.height=n.lineHeight.value*n.characters.split('\n').length+2;
    n.fontFamily=/[\u3400-\u9fff]/.test(n.characters)?'Microsoft YaHei, Noto Sans SC, Inter':'Inter, Microsoft YaHei';
  }
  const names={
    '01-conversation':'01 / 对话','02-takeover':'02 / 全屏浏览器','03-files':'03 / 文件',
    '05-routines':'05 / 定时例程','06-bot-settings':'06 / Bot 设置','07-app-settings':'07 / 应用设置',
    '08-new-bot':'08 / 新建 Bot','09-sign-in':'09 / 登录',
    'm01-bots':'M01 / Bot 列表','m02-chat':'M02 / 对话','m03-workspace':'M03 / 文件',
    'm04-takeover':'M04 / 全屏浏览器','10-design-system':'10 / 界面规范','00-overview':'00 / 设计总览',
  };
  root.name=names[screen];
  const active=new Set(all(root));
  const hiddenPaths=[];
  const changes=[];
  for(const {node:n,path,before:b} of captured){
    const base={screen,path,before:{type:b.type,name:b.name,text:b.characters,x:b.x,y:b.y,width:b.width,height:b.height}};
    if(!active.has(n)){
      if(!hiddenPaths.some(p=>p.length<path.length&&p.every((v,i)=>v===path[i]))){changes.push({...base,hide:true});hiddenPaths.push(path);}
      continue;
    }
    const properties={};
    for(const key of ['name','x','y','width','height','fontSize','fontFamily','textAlignHorizontal']){
      if(key==='height'&&n.type==='TEXT')continue;
      if(n[key]!==b[key])properties[key]=n[key];
    }
    const text=n.characters!==b.characters?n.characters:undefined;
    if(Object.keys(properties).length||text!==undefined)changes.push({...base,...(text!==undefined?{text}:{}),...(Object.keys(properties).length?{properties}:{})});
  }
  return {root,changes};
}
