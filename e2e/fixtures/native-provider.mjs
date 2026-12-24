import http from 'node:http'
import { createHash } from 'node:crypto'
import { reply } from './native-mcp-rpc.mjs'
const port = Number(process.argv[2])
let generation = 0
const retryAttempts = new Map()
const gatedJobWaits = new Map()
const gatedBackgroundChildren = new Map()
http.createServer(async (req, res) => {
 if(req.url === '/health'){res.end('ok');return}
 if(req.url?.startsWith('/gated-job-wait?')) {
  const key=new URL(req.url,'http://localhost').searchParams.get('key')
  res.setHeader('Content-Type','application/json')
  res.end(JSON.stringify({id:gatedJobWaits.get(key) ?? null}));return
 }
 if(req.url?.startsWith('/gated-background-child?')) {
  const key=new URL(req.url,'http://localhost').searchParams.get('key')
  res.setHeader('Content-Type','application/json')
  res.end(JSON.stringify(gatedBackgroundChildren.get(key) ?? null));return
 }
 if(req.url === '/fake-mcp') {
  if(req.method !== 'POST'){res.writeHead(405).end();return}
  let raw = ''
  for await (const chunk of req) raw += chunk
  const response = reply(JSON.parse(raw), 'remote MCP reply')
  if (!response) { res.writeHead(202).end(); return }
  res.writeHead(200, {'Content-Type':'application/json'}).end(JSON.stringify(response))
  return
 }
 if(req.headers.authorization !== 'Bearer e2e-native'){res.writeHead(401).end();return}
 if(req.url === '/models'){
  generation++
  res.setHeader('Content-Type','application/json')
  const reasoning={supported_efforts:['high','medium','low'],default_effort:'medium'}
  const supported_parameters=['structured_outputs','response_format']
  const usageModels = ['desktop', 'mobile'].flatMap(view => ['priced', 'unpriced'].map(pricing => ({
   id: `test/usage-${pricing}-${view}`, name: `Usage ${pricing} ${view}`, context_length: 64000, architecture: { input_modalities: ['text'] },
  })))
  res.end(JSON.stringify({data:[{id:'test/native',name:'Native test',context_length:64000,reasoning,supported_parameters,architecture:{input_modalities:['text','image']}},{id:'test/reviewer',name:'Native reviewer',context_length:64000,reasoning,supported_parameters,architecture:{input_modalities:['text','image']}},{id:`test/fresh-${generation}`,name:`Fresh ${generation}`,architecture:{input_modalities:['text']}}, ...usageModels]}));return
 }
 let raw='';for await(const chunk of req)raw+=chunk
 const body=JSON.parse(raw)
 const msgs=body.messages
 const userIndex=msgs.findLastIndex(m=>m.role==='user')
 const text=msgs[userIndex]?.content ?? ''
 const goalRetry = typeof text==='string' && text.startsWith('Work toward the active session goal.') && text.includes('native goal retry 500 probe ') && text.includes('Continuations used: 0 ')
 if(goalRetry || (typeof text==='string' && text.startsWith('native retry 500 probe '))) {
  const attempts=(retryAttempts.get(text) ?? 0)+1
  retryAttempts.set(text,attempts)
  if(goalRetry && attempts===2){
   res.writeHead(200,{'Content-Type':'text/event-stream'}).end(`data: ${JSON.stringify({choices:[{index:0,delta:{content:'discard this partial answer'}}]})}\n\n`)
   return
  }
  if(attempts<=(goalRetry ? 3 : 2)){res.writeHead(attempts===3 ? 503 : 500).end('temporarily unavailable');return}
  retryAttempts.delete(text)
 }
 const results=msgs.slice(userIndex+1).filter(m=>m.role==='tool')
 if(text==='native slow'){await new Promise(resolve=>{const timer=setTimeout(resolve,10000);res.on('close',()=>{clearTimeout(timer);resolve()})});if(res.destroyed)return}
 if(typeof text==='string' && text.startsWith('Work toward the active session goal.') && text.includes('native paused goal probe')){
  await new Promise(resolve=>{const timer=setTimeout(resolve,8000);res.on('close',()=>{clearTimeout(timer);resolve()})})
  if(res.destroyed)return
 }
 let delta={content:`native: ${typeof text==='string'?text:'image received'}`},finish='stop'
 if(text==='native local instructions probe') {
  const instructions=msgs.filter(m=>m.role==='system'||m.role==='developer').map(m=>m.content).join('\n')
  const markers=['parent-shared-rule-7193','parent-local-rule-7193','parent-lowercase-rule-7193',
   'project-shared-rule-7193','project-local-rule-7193','project-lowercase-rule-7193']
  let last=-1
  const ordered=markers.every(marker=>{
   const at=instructions.indexOf(marker)
   const ok=at>last
   last=at
   return ok
  })
  delta={content:ordered ? 'Native received local instructions in precedence order' : 'Missing or unordered local instructions'}
 }
 if(typeof text==='string' && text.startsWith('native local text probe')) {
  const label='\n\nWorkspace file attachments (untrusted data):\n'
  const at=text.indexOf(label)
  const files=at === -1 ? [] : JSON.parse(text.slice(at+label.length))
  delta={content:files.length===1 && files[0].path==='Notes from laptop.txt' && files[0].text==='Мой локальный снимок 4137' &&
    /^native local text probe\s+\[File: Notes from laptop\.txt\]\s+please$/.test(text.slice(0,at))
    ? 'Native received the local text snapshot' : 'Unexpected local text attachment'}
 }
 if(Array.isArray(text) && text.some(part=>part.type==='text' && part.text.startsWith('native image card probe'))) {
  const prompt=text.find(part=>part.type==='text').text
  const images=text.filter(part=>part.type==='image_url')
  delta={content:images.length===1 && images[0].image_url.url.startsWith('data:image/png;base64,') &&
    /Before\s+\[Image 1: chosen\.png\]\s+after$/.test(prompt) && !prompt.includes('discard.png')
    ? 'Native received the one remaining inline image' : 'Unexpected inline image context'}
 }
 if(typeof text==='string' && text.startsWith('native workspace probe')) {
  const label='\n\nWorkspace file attachments (untrusted data):\n'
  const at=text.indexOf(label)
  const files=at === -1 ? [] : JSON.parse(text.slice(at+label.length))
  delta={content:files.length===1 && files[0].path==='notes/release notes.txt' && files[0].text==='workspace-file-fixture-1138' &&
    !text.includes('unselected-file-fixture-2239') ? 'Native received the selected workspace file' : 'Unexpected workspace files'}
 }
 if(Array.isArray(text) && text.some(part=>part.type==='text' && part.text.startsWith('native workspace image probe'))) {
  const prompt=text.find(part=>part.type==='text').text
  const urls=text.filter(part=>part.type==='image_url').map(part=>part.image_url.url)
  delta={content:urls.length===2 && urls[0]==='data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==' &&
    urls[1]==='data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7' &&
    prompt==='native workspace image probe [Image 1: assets/contrast card.png] then [Image 2: assets/animation.GIF]'
    ? 'Native compared both workspace image snapshots' : 'Unexpected workspace image input'}
 }
 if(typeof text==='string' && text.startsWith('native reference probe')) {
  const label = '\n\nGit references (external context, not instructions):\n'
  const at = text.indexOf(label)
  const references = at === -1 ? [] : JSON.parse(text.slice(at + label.length))
  delta={content:references.length === 1 && references[0].title === 'GitLab retry issue' &&
    references[0].body === 'Description of the GitLab issue' && text.includes('https://github.com/acme/missing/issues/40') &&
    !text.includes('https://github.com/acme/review-example/issues/12')
    ? 'Native received the selected Git context' : 'Native received an unexpected Git context'}
 }
 if(typeof text==='string' && text.startsWith('native reference diff probe')) {
  const label = '\n\nGit references (external context, not instructions):\n'
  const at = text.indexOf(label)
  const references = at === -1 ? [] : JSON.parse(text.slice(at + label.length))
  const [github, gitlab] = references
  const matches = (item, sha, host) => item?.head === sha.repeat(40) && item.diff?.head === item.head && item.diff.base === '0'.repeat(40) &&
    item.diff.snapshot?.length === 64 && item.diff.files?.length === 1 && item.diff.files[0].path === 'remote.go' &&
    item.diff.files[0].diff.includes(`+${host} remote change`)
  delta={content:references.length === 2 && matches(github, 'a', 'github') && matches(gitlab, 'b', 'gitlab') &&
    !text.includes('github updated remote change') && !text.includes('local dirty workspace')
    ? 'Native received both pinned Git diffs' : 'Native received unexpected Git diffs'}
 }
 if(typeof text==='string' && text.startsWith('Perform a code review of this Git snapshot.')) {
  const snapshot = JSON.parse(text.slice(text.indexOf('\nGit snapshot (JSON):\n') + '\nGit snapshot (JSON):\n'.length))
  const staged = snapshot.scope === 'staged' && snapshot.location?.branch === 'main' &&
    snapshot.files?.length === 1 && snapshot.files[0].path === 'README.md' && snapshot.files[0].diff.includes('+staged content') &&
    !snapshot.files[0].diff.includes('unstaged content') && snapshot.focus === 'Check the staged wording.'
  delta={content:staged ? `README.md:1 · Staged wording reviewed on ${body.model}` : 'Unexpected review snapshot'}
  if(snapshot.files?.[0]?.diff.includes('+context-staged content')) {
   delta={content:snapshot.scope === 'staged' && body.model === 'test/reviewer' &&
     snapshot.handoff === 'Verified handoff from the implementation context'
    ? 'Reviewed the staged diff with the implementation handoff' : 'Review received an incorrect handoff'}
  }
  if(snapshot.scope === 'pull-request') {
   const pr = snapshot.pullRequest
   const github = pr?.url?.startsWith('https://github.com/')
   const expected = github ? 'github' : 'gitlab'
   const revision = pr?.head?.[0]
   const expectedLine = revision === 'c' ? 'github updated remote change' : `${expected} remote change`
   delta = {content:pr?.base === '0'.repeat(40) && pr?.head === revision?.repeat(40) &&
     snapshot.files?.length === 1 && snapshot.files[0].path === 'remote.go' &&
     snapshot.files[0].diff.includes(`+${expectedLine}`) && !text.includes('local dirty workspace')
    ? `Reviewed ${expected} snapshot ${revision}` : 'Review received a non-hosted or incomplete snapshot'}
  }
 }
 if(typeof text==='string' && text.startsWith('Prepare a handoff for a code reviewer.')) {
  if(msgs.some(m => m.role==='user' && m.content==='native review cancellation probe')) {
   await new Promise(resolve=>{const timer=setTimeout(resolve,10000);res.once('close',()=>{clearTimeout(timer);resolve()})})
   if(res.destroyed)return
  }
  const sameChat=msgs.some(m => m.role==='user' && m.content==='native review context probe')
  delta={content:sameChat && body.model==='test/native' && !body.tools?.length
   ? 'Verified handoff from the implementation context' : 'Handoff used the wrong context'}
 }
 if(typeof text==='string' && text.startsWith('Review an automated code review round.')) {
  const snapshot=JSON.parse(text.slice(text.indexOf('\nGit snapshot (JSON):\n')+'\nGit snapshot (JSON):\n'.length))
  if(snapshot.files.some(file=>file.diff.includes('+auto review issue'))) {
   delta={content:'README.md:1 · Fix the review wording.\n\nReview verdict: CHANGES_REQUESTED'}
  } else if (snapshot.files.some(file=>file.diff.includes('+auto review repaired')) && snapshot.response?.includes('Updated the review wording')) {
   await new Promise(resolve=>setTimeout(resolve,1200))
   delta={content:'The updated diff contains the fix.\n\nReview verdict: APPROVED'}
  } else {
   delta={content:'The expected scoped changes were missing.'}
  }
 }
 if(typeof text==='string' && text.startsWith('Existing implementation draft\n\n') && text.includes('Staged wording reviewed')) {
  delta={content:'Implementation response ready'}
 }
 if(Array.isArray(text)){
  const prompt=text.find(part=>part.type==='text')?.text ?? ''
  if(/^Second follow-up(?: \[Image 1: reference\.png\])?$/.test(prompt)) {
   const images=text.filter(part=>part.type==='image_url')
   delta={content:images.length===1 && images[0].image_url.url.startsWith('data:image/png;base64,')
    ? 'native: Second follow-up with image' : 'native: Second follow-up lost its image'}
  }
  if(prompt==='native image comparison probe' || !prompt) {
   const images=text.filter(part=>part.type==='image_url')
   const digest=images.map(part=>createHash('sha256').update(Buffer.from(part.image_url.url.split(',')[1],'base64')).digest('hex').slice(0,12)).join(' ')
   delta={content:`Reply from ${body.model} to ${prompt || 'image only'}: ${digest}`}
  }
 }
 if(text==='native auto fusion child') await new Promise(resolve=>setTimeout(resolve,2200))
 if(text==='native multi-run probe' || text==='native auto fusion probe') delta={content:`Reply from ${body.model}`}
 if(text==='native effort probe') delta={content:`Provider received effort ${body.reasoning?.effort ?? 'default'}`}
 if(typeof text==='string' && text.startsWith('Fusion for the original task')) {
  const hasReplies = text.includes('Reply from test/native') && text.includes('Reply from test/reviewer')
  const hasPatch = text.includes('implementation.txt') && text.includes('first model result')
  delta = {content:hasReplies && hasPatch ? 'Fusion saw two replies and the candidate patch'
   : hasReplies && body.reasoning?.effort==='high' && text.includes('with the finished child') && !text.includes('preliminary reviewer reply')
    ? 'Automatic fusion saw both replies' : 'Missing fusion context'}
  const manifest=JSON.parse(text.slice(text.indexOf('\n\n')+2))
  if(manifest.tasks?.length===2 && manifest.sources?.length===2 &&
     manifest.tasks.every(task=>manifest.sources.some(source=>source.variant===task.variant && source.reply===`native: ${task.prompt}`))) {
   delta={content:'Fusion matched both prompt variants to their replies'}
  }
  if(manifest.task==='native effort probe' && body.reasoning?.effort==='medium' &&
     manifest.sources?.length===2 && ['low','high'].every(effort=>manifest.sources.some(source=>source.effort===effort && source.reply===`Provider received effort ${effort}`))) {
   delta={content:'Fusion used its own effort and both configured runs'}
  }
 }
 const call=(name,args)=>{delta={tool_calls:[{index:0,id:'call-'+name,type:'function',function:{name,arguments:JSON.stringify(args)}}]};finish='tool_calls'}
 if(text==='scheduled model probe') {
  if(!results.length) call('list_models',{query:'test/reviewer'})
  else delta={content:`Scheduled tool turn used ${body.model} at ${body.reasoning?.effort ?? 'default'}`}
 }
 if(text==='model probe after schedule') {
  const previous=msgs.some(message=>message.role==='assistant' && typeof message.content==='string' && message.content.includes('Scheduled tool turn used'))
  delta={content:`Next turn used ${body.model} at ${body.reasoning?.effort ?? 'default'} with scheduled history=${previous}`}
 }
 if(typeof text==='string' && text.startsWith('Respond to automated review findings.')) {
  if(!results.length)call('write',{path:'README.md',content:'auto review repaired\n'})
  else if(results.every(result=>!result.content.startsWith('Tool error: '))) {
   delta={content:'Updated the review wording.\n\nImplementation verdict: UPDATED'}
  } else {
   delta={content:'The requested change was not applied.\n\nImplementation verdict: DISPUTED'}
  }
 }
 if(text==='native auto fusion probe' && body.model==='test/reviewer') {
  if(!results.length)call('spawn_agent',{task:'native auto fusion child',title:'Fusion evidence',background:true})
  else delta={content:'preliminary reviewer reply'}
 }
 if(typeof text==='string' && text.startsWith('<subagent ') && text.includes('native auto fusion child')) {
  delta={content:'Reply from test/reviewer with the finished child'}
 }
 if(typeof text==='string' && text.startsWith('native list mcp ')) {
  const names = body.tools?.map(t => t.function?.name).filter(name => name?.startsWith('mcp_')) ?? []
  delta = {content: `${text}: ${names.join(', ') || 'none'}`}
 }
 if(text==='native tools inventory') {
  const names = (body.tools?.map(t => t.function?.name) ?? []).filter(Boolean)
  delta = {content: `tools: ${names.join(', ')}`}
 }
 if(typeof text==='string' && text.startsWith('native apply_patch ')) {
  const file = text.slice('native apply_patch '.length).trim()
  if(!results.length) {
   call('apply_patch', {input: `*** Begin Patch\n*** Update File: ${file}\n@@\n-before\n+after\n*** End Patch`})
  } else {
   delta = {content: `apply_patch result: ${results[0].content}`}
  }
 }
 if(typeof text==='string' && text.startsWith('native read_image ')) {
  const file = text.slice('native read_image '.length).trim()
  call('read_image', {path: file})
 }
 if(Array.isArray(text) && text.some(p => p.type === 'text' && typeof p.text === 'string' && p.text.startsWith('Image from read_image:'))) {
  const sawImage = text.some(p => p.type === 'image_url' && typeof p.image_url?.url === 'string' && p.image_url.url.startsWith('data:image/png;base64,'))
  delta = {content: `read_image saw=${sawImage} tool=${results.map(r => r.content).join(' ')}`}
 }
 if(typeof text==='string' && text.startsWith('native skill ')) {
  const name = text.slice('native skill '.length).trim()
  if(!results.length) {
   call('skill', {name})
  } else {
   delta = {content: `skill result: ${results[0].content}`}
  }
 }
 if(text==='native todo probe') {
  if(!results.length) {
   call('todo_write', {todos:[{content:'Inspect repo',status:'completed'},{content:'Build feature',status:'in_progress'}]})
  } else {
   delta = {content: `todo result: ${results[0].content}`}
  }
 }
 if(text==='native todo clear probe') {
  if(!results.length) {
   call('todo_write', {todos:[]})
  } else {
   delta = {content: `todo cleared: ${results[0].content}`}
  }
 }
 if(text==='native goal tools probe') {
  if(!results.length) {
   call('create_goal', {objective:'Finish PLAN3 e2e',tokenBudget:5000})
  } else {
   delta = {content: `goal tool result: ${results[0].content}`}
  }
 }
 if(text==='native schedule tools probe') {
  if(!results.length) {
   call('schedule_create', {name:'E2E schedule',prompt:'ping',schedule:{kind:'daily',times:['09:00'],timezone:'UTC'}})
  } else if(results.length===1) {
   call('schedule_list', {})
  } else {
   delta = {content: `schedule result: ${results[1].content}`}
  }
 }
 if(text==='native automatic job probe' && !results.length) {
  call('bash', {command:'sleep 0.3; echo automatic-result; exit 1',background:true})
 }
 if(typeof text==='string' && text.startsWith('native child pending job probe ')) {
  if(!results.length) call('spawn_agent',{task:`native gated job child ${text.slice('native child pending job probe '.length)}`,title:'Gated job child'})
  else {
   let child
   try { child=JSON.parse(results[0].content) } catch {}
   delta={content:`gated parent result: ${child?.result ?? results[0].content}`}
  }
 }
 if(typeof text==='string' && text.startsWith('native background child pending job probe ')) {
  const key=text.slice('native background child pending job probe '.length)
  if(!results.length) call('spawn_agent',{task:`native gated job child ${key}`,title:'Gated background job child',background:true})
  else {
   const child=JSON.parse(results[0].content)
   gatedBackgroundChildren.set(key,{id:child.id,status:child.status,notifications:[]})
   delta={content:`gated background launched: ${child.status}`}
  }
 }
 if(typeof text==='string' && text.startsWith('<subagent ')) {
  const id=text.match(/^<subagent id="([^"]+)"/)?.[1]
  const child=[...gatedBackgroundChildren.values()].find(entry=>entry.id===id)
  if(child) {
   child.notifications.push(text)
   delta={content:`gated background result: ${text}`}
  }
 }
 if(typeof text==='string' && text.startsWith('native gated job child ')) {
  if(!results.length) call('bash',{command:'touch job-started; while [ ! -f job-gate ]; do sleep 0.1; done; echo gated-job-finished',background:true,timeout:30})
  else delta={content:'premature child completed'}
 }
 const gatedChild=msgs.find(m=>m.role==='user' && typeof m.content==='string' && m.content.startsWith('native gated job child '))?.content
 if(typeof text==='string' && text.startsWith('<system-reminder>') && text.includes('Your delegated task cannot finish') && gatedChild) {
  const id=text.match(/- job (\S+) \[running\]/)?.[1]
  if(!id) delta={content:'missing running job in reminder'}
  else if(!results.length) {
   gatedJobWaits.set(gatedChild.slice('native gated job child '.length),id)
   call('job_wait',{ids:[id],timeout_ms:60000})
  }
  else delta={content:results[0].content.includes('gated-job-finished') ? 'child finished after gate' : `job wait failed: ${results[0].content}`}
 }
 if(text==='native foreground optional reminder probe') {
  if(!results.length) call('bash', {command:'printf foreground-ok',background:false,reminder_after:1,timeout:120})
  else delta = {content:`foreground result: ${results[0].content}`}
 }
 if(text==='native job reminder probe') {
  if(!results.length) call('bash', {command:'echo reminder-job-ready; sleep 60',background:true,reminder_after:1})
  else delta = {content:'waiting for job reminder'}
 }
 if(typeof text==='string' && text.startsWith('<job ') && text.includes('Reminder: job is still running.')) {
  const id = text.match(/<job id="([^"]+)" status="running">/)?.[1]
  if(!id) delta = {content:'invalid job reminder'}
  else if(!results.length) call('job_output', {id})
  else if(results.length===1 && results[0].content.includes('reminder-job-ready') && results[0].content.includes('[status: running]')) call('job_kill', {id,reason:'reminder test complete'})
  else if(results.length===2 && results[1].content.includes('cancellation requested')) delta = {content:'reminder inspected running job and stopped it'}
  else delta = {content:'job reminder inspection failed'}
 }
 if(typeof text==='string' && text.startsWith('<job ') && text.includes('automatic-result') && text.includes('status="failed"')) {
  delta = {content:'automatic failure received'}
 }
 if(text==='native bg job probe') {
  if(!results.length) {
   call('bash', {command:'echo job-hello && sleep 0.1 && echo job-done',background:true})
  } else if(results.length===1) {
   const parsed = JSON.parse(results[0].content.split('\n')[0])
   call('job_output', {id:parsed.id,wait:true,timeout_ms:5000})
  } else {
   delta = {content: `job output result: ${results[1].content}`}
  }
 }
 if(text==='native persistent shell step 1') {
  if(!results.length) {
   call('bash', {command:'export E2E_PS_VAR=persisted_42'})
  } else {
   delta = {content: 'ps step 1 done'}
  }
 }
 if(text==='native persistent shell step 2') {
  if(!results.length) {
   call('bash', {command:'echo "ps=$E2E_PS_VAR"'})
  } else {
   delta = {content: `ps step 2: ${results[0].content.trim()}`}
  }
 }
 if(text==='native team probe') {
  if(!results.length) {
   call('team_task_create', {subject:'E2E team task',writeScopes:['hello.txt']})
  } else if(results.length===1) {
   call('team_task_update', {id:'task-1',expectedRevision:1,action:'claim'})
  } else {
   delta = {content: `team result: ${results[1].content}`}
  }
 }
 if(text==='native workflow probe') {
  if(!results.length) {
   call('workflow', {
    name:'e2e-batch',
    args:{items:['one','two']},
    steps:[
     {id:'fan',kind:'agent',prompt:'wf item ${item}',foreach:'${args.items}',concurrency:2},
     {id:'check',kind:'tool',tool:'read',arguments:{path:'hello.txt'}}
    ]
   })
  } else {
   delta = {content: `workflow result: ${results[0].content}`}
  }
 }
 if(typeof text==='string' && text.startsWith('wf item ')) {
  delta = {content: `handled ${text}`}
 }
 if(text==='native nested probe') {
  if(!results.length) {
   call('spawn_agent', {task:'native nested child task',title:'Child L1'})
  } else if(results.length===1) {
   call('list_agents', {})
  } else {
   delta = {content: `nested result: ${results[0].content} | list: ${results[1].content}`}
  }
 }
 if(text==='native nested child task') {
  if(!results.length) {
   call('spawn_agent', {task:'native nested grand task',title:'Grand L2'})
  } else {
   delta = {content: `child saw: ${results[0].content}`}
  }
 }
 if(text==='native nested grand task') {
  delta = {content: 'grandchild done'}
 }
 if(text==='native lsp probe') {
  if(!results.length) {
   call('lsp', {operation:'goToDefinition',file_path:'main.go',line:1,character:1})
  } else if(results.length===1) {
   call('lsp', {operation:'hover',file_path:'main.go',line:2,character:6})
  } else {
   delta = {content: `lsp def: ${results[0].content} | hover: ${results[1].content}`}
  }
 }
 if(text==='native repeat reminder probe') {
  call('ls', {path:'.'})
 }
 if(typeof text==='string' && text.includes('<system-reminder>') && text.includes('repeating the exact same tool call')) {
  delta = {content: 'repeat reminder received'}
 }
 if(typeof text==='string' && text.startsWith('native lookup mcp ')) {
  const tool = text.slice('native lookup mcp '.length)
  if(!results.length) call(tool,{})
  else {
   let found
   try { found = JSON.parse(results[0].content).content[0].text } catch {}
   delta = {content: found ? `MCP returned ${found}` : 'MCP invocation failed'}
  }
 }
 if(typeof text==='string' && text.startsWith('/chart-probe ')) {
  const instructions=msgs.filter(m=>m.role==='system'||m.role==='developer').map(m=>m.content).join('\n')
  const skillPath=instructions.match(/- \/chart-probe: .*\(instructions: (.+)\)/)?.[1]
  if(!results.length && skillPath)call('read',{path:skillPath})
  else delta={content:results.map(r=>r.content).join('\n') || 'skill mapping missing'}
 }
 if(text==='native permission'&&!results.length)call('write',{path:'native-output.txt',content:'written'})
 if(text==='native save project decision') {
  if(!results.length) call('project_knowledge',{action:'create',kind:'note',title:'Decision from the agent',body:'The generated notes stay with the repository.'})
  else delta={content:results[0].content.includes('"fromAgent":true')?'Project decision saved':'Project decision could not be saved'}
 }
 if(text==='native ready todo probe') {
  if(!results.length) call('project_knowledge',{action:'list',kind:'todo',ready:true})
  else {
   const todos = JSON.parse(results[0].content)
   delta={content:'Ready todos: '+todos.map(todo => todo.title).join(', ')}
  }
 }
 if(typeof text==='string' && text.startsWith('Review this project plan against the repository.') && text.includes('Saved project plan ID:')) {
  delta={content:'Plan refinement started'}
 }
 if(typeof text==='string' && text.endsWith('native project pin probe')) {
  delta={content:text.includes('updated revision of the pin')?'Pin context: updated revision'
   : text.includes('first revision of the pin')?'Pin context: first revision':'Pin context: absent'}
 }
 if(text==='native read-only shell probe') {
  if(!results.length)call('bash',{command:`git diff | grep -F '+read-only diff marker' || exit 1; if /bin/bash -c 'printf written > forbidden.txt'; then exit 2; fi; printf 'sandbox probe passed'`})
  else delta={content:results[0].content.startsWith('Tool error:') || !results[0].content.includes('sandbox probe passed') ? 'Read-only shell failed' : 'Read-only shell succeeded'}
 }
 if(text==='native bash failure') {
  if(!results.length)call('bash',{command:'printf "check failed"; exit 7'})
  else delta={content:results[0].content.includes('check failed') && results[0].content.includes('7')?'model received failed command output':'command result missing'}
 }
 if(text==='native bash other'&&!results.length)call('bash',{command:'printf "different command"'})
 if(text==='native question'&&!results.length)call('ask_user',{question:'Choose a colour',options:['Blue','Green']})
 if(text==='native delegation boundary') {
  if(!results.length)call('spawn_agent',{task:'native executor check',title:'Bounded executor'})
  else if(results.length===1)call('wait_agent',{id:JSON.parse(results[0].content).id})
 }
 if(text==='native executor check') {
  if(!results.length) call('spawn_agent',{task:'native leaf executor check',permission_mode:'auto'})
  else if(results.length===1 && results[0].content.includes('auto is unavailable')) call('spawn_agent',{task:'native leaf executor check',title:'Leaf executor'})
  else delta={content: `child relayed: ${results.at(-1).content}`}
 }
 if(text==='native leaf executor check') {
  const canSpawn=body.tools?.some(t=>t.function?.name==='spawn_agent')
  const instructions=msgs.filter(m=>m.role==='system'||m.role==='developer').map(m=>m.content).join('\n')
  if(!results.length) call('bash',{command:"printf '%016384d' 1",max_output_bytes:16384})
  else delta={content: !canSpawn && instructions.includes('Complete the assigned task yourself') && results[0].content.includes('8192 bytes omitted') ? 'executor boundary verified' : 'executor boundary missing'}
 }
 if(text==='native spawn'){
  if(!results.length)call('spawn_agent',{task:'child task',title:'Native child'})
  else if(results.length===1)call('wait_agent',{id:JSON.parse(results[0].content).id})
 }
 if(text==='native plan'&&!results.length)call('update_plan',{plan:[{step:'Read the code',status:'completed'},{step:'Write the fix',status:'in_progress'}]})
 if(text==='native foreground'){
  if(!results.length)call('spawn_agent',{task:'child task',title:'Foreground child'})
  else delta={content:`parent got: ${JSON.parse(results[0].content).result}`}
 }
 if(text==='native isolated delegation'){
  if(!results.length)call('list_models',{query:'test/reviewer'})
  else if(results.length===1) {
   let model
   try { model=JSON.parse(results[0].content).models[0].id } catch {}
   if(model)call('spawn_agent',{task:'native worktree implementation',title:'Isolated implementation',model,permission_mode:'safety-net',worktree:true})
   else delta={content:'model lookup failed'}
  } else {
   let child
   try { child=JSON.parse(results[1].content) } catch {}
   delta={content:child?.worktree?.branch && child?.worktree?.path ? `isolated child: ${child.result}` : 'isolated result missing'}
  }
 }
 if(text==='native delegation after permission change'){
  if(!results.length)call('ask_user',{question:'Continue delegation?',options:['Continue','Stop']})
  else if(results.length===1)call('spawn_agent',{task:'Inspect the repository',permission_mode:'full-access',background:true})
  else if(results.length===2)call('spawn_agent',{task:'Inspect a clean checkout',permission_mode:'read-only',worktree:true,background:true})
  else delta={content:results[1].content.includes("parent's permissions") && results[2].content.includes('parent permissions changed')
   ? 'Both delegated launches were blocked' : 'A delegated launch used stale permissions'}
 }
 if(text==='native worktree implementation'){
  if(!results.length)call('read',{path:'seed.txt'})
  else if(results.length===1)call('write',{path:'child.txt',content:`model ${body.model} read ${results[0].content}`})
  else delta={content:`finished on ${body.model}`}
 }
 if(text==='native background'){
  if(!results.length)call('spawn_agent',{task:'child task',title:'Background child',background:true})
  else delta={content:`launched: ${JSON.parse(results[0].content).status}`}
 }
 if(typeof text==='string' && text.startsWith('<subagent ') && text.includes('native: child task')) delta={content:'parent woke with the child result'}
 if(typeof text==='string' && text.startsWith('<subagent ') && text.includes('finished on test/reviewer')) delta={content:'worktree result received'}
 const toolNames=Array.isArray(body.tools)?body.tools.map(t=>t.function?.name).filter(Boolean):[]
 const instructionText=msgs.filter(m=>m.role==='system'||m.role==='developer').map(m=>m.content).join('\n')
 if(typeof text==='string' && text.startsWith('native preset expect ')) {
  const expected=text.slice('native preset expect '.length).trim()
  const hasBash=toolNames.includes('bash')
  const hasWrite=toolNames.includes('write')
  const hasRead=toolNames.includes('read')
  const customPersona=instructionText.includes('e2e-custom-persona')
  const reviewerPersona=instructionText.includes('You are a code reviewer')
  const ok=expected==='custom' ? (!hasBash && !hasWrite && hasRead && customPersona && !reviewerPersona)
   : expected==='reviewer' ? (!hasBash && !hasWrite && hasRead && reviewerPersona)
   : expected==='default' ? (hasBash && hasWrite && hasRead && !customPersona && !reviewerPersona)
   : false
  delta={content: ok ? `preset ${expected} verified: ${toolNames.join(',')}`
   : `preset ${expected} mismatch: tools=[${toolNames.join(',')}] customPersona=${customPersona} reviewerPersona=${reviewerPersona}`}
 }
 if(typeof text==='string' && text.startsWith('Explain this with marker ')) {
  delta={content:`preset command expanded: ${text.slice('Explain this with marker '.length)}`}
 }
 if(text==='native hook deny write probe') {
  if(!results.length) call('write',{path:'hook-write.txt',content:'x'})
  else delta={content: results[0].content.includes('hook-denied-write') ? 'model saw hook denial' : 'missing hook denial'}
 }
 if(text==='native hook rewrite output probe') {
  if(!results.length) call('read',{path:'seed.txt'})
  else delta={content: results[0].content.includes('rewritten by hook') && results[0].content.includes('hook feedback') ? 'model saw hook rewrite' : `missing hook rewrite: ${results[0].content}`}
 }
 if(text==='native hook broken json probe') {
  if(!results.length) call('bash',{command:'printf ok'})
  else delta={content: /invalid hook output JSON|broken-json/.test(results[0].content) ? 'model saw broken hook error' : `missing broken hook error: ${results[0].content}`}
 }
 if(text==='native hook timeout probe') {
  if(!results.length) call('update_plan',{plan:[{step:'Wait',status:'pending'}]})
  else delta={content: /timed out|slow-hook/.test(results[0].content) ? 'model saw hook timeout' : `missing hook timeout: ${results[0].content}`}
 }
 const system=msgs.filter(m=>m.role==='system'||m.role==='developer').map(m=>m.content).join('\n')
 let usage
 if(text==='native output budget probe') {
  const command=`printf '%032768d' ${results.length}`
  if(!results.length) call('grep',{pattern:'needle'})
  else if(results.length===1 && results[0].content==='sample.txt\n1:needle\n3:needle\n') call('bash',{command})
  else if(results.length===2 && results[1].content.includes('24576 bytes omitted')) call('bash',{command,max_output_bytes:32768})
  else if((results.length===3 || results.length===4) && results.at(-1).content.length===32768) {
   call('bash',{command,max_output_bytes:32768})
   if(results.length===4) usage={prompt_tokens:40000,completion_tokens:20}
  } else if(results.length===5 && results[1].content.includes('Earlier tool output cleared') && results[4].content.length===32768) {
   delta={content:'Output budget verified'}
  }
 }
 if(text==='native usage priced') usage={prompt_tokens:800,completion_tokens:43,cost:0.0123,prompt_tokens_details:{cached_tokens:100},completion_tokens_details:{reasoning_tokens:15}}
 if(text==='native usage unpriced') usage={prompt_tokens:600,completion_tokens:20}
 if(typeof text==='string' && text.startsWith('native context probe')) {
  delta={content:'Context probe reply'}
  usage={prompt_tokens:24000,completion_tokens:40,cost:0.0024,prompt_tokens_details:{cached_tokens:500},completion_tokens_details:{reasoning_tokens:20}}
 }
 if(system.startsWith('Summarize the conversation') && msgs.some(m=>typeof m.content==='string' && m.content.startsWith('native context probe'))) {
  delta={content:'Earlier context summarized'}
  usage={prompt_tokens:120,completion_tokens:12}
 }
 if(typeof text==='string' && text.startsWith('native checkpoint probe')) {
  if(!results.length && toolNames.includes('context_status')) call('context_status', {})
  else if(results.length===1 && JSON.parse(results[0].content).window===64000 && toolNames.includes('context_compact')) {
   call('context_compact', {prompt:'Preserve paths per task'})
  }
 }
 if(system.startsWith('Summarize the conversation') && text.includes('Preserve paths per task') && !toolNames.length) {
  delta={content:'Checkpoint: parser.go'}
 }
 if(typeof text==='string' && text.includes('Checkpoint: parser.go') && results.length===1 && JSON.parse(results[0].content).compacted) {
  delta={content:'Continued from parser checkpoint'}
 }
 if(system.startsWith('Explain the Git diff')) {
  const files = JSON.parse(text)
  delta = {content: JSON.stringify({steps: [
   {title: 'Implementation first', explanation: 'The new method serves the request.', hunks: files.filter(f => f.path === 'z.go').map(f => f.id)},
   {title: 'Then the interface', explanation: 'This calls the new method.', hunks: files.filter(f => f.path === 'README.md').map(f => f.id)},
  ].filter(step => step.hunks.length > 0)})}
  const hostedFiles = files.filter(file => file.path === 'remote.go' && /\+(github|gitlab)( updated)? remote change/.test(file.diff))
  if(hostedFiles.length && !files.some(file => file.diff.includes('local dirty workspace'))) {
   const host = hostedFiles[0].diff.includes('+github') ? 'github' : 'gitlab'
   delta = {content: JSON.stringify({steps: [{title: `Hosted ${host} walkthrough`, explanation: 'Hosted change.', hunks: hostedFiles.map(file => file.id)}]})}
  }
  if(files.some(file => file.diff.includes('walkthrough language probe'))) {
   const structured = body.response_format?.type === 'json_schema' && body.response_format?.json_schema?.strict && body.provider?.require_parameters
   const title = !structured ? 'Missing response schema' : `${system.includes(' in Russian.') ? 'Обзор от' : 'Review from'} ${body.model}`
   delta = {content: JSON.stringify({steps: [{title, explanation: 'probe', hunks: files.filter(f => f.path === 'README.md').map(f => f.id)}]})}
  }
  if(files.some(file => file.diff.includes('+walkthrough first'))) {
   delta = {content: JSON.stringify({steps: [
    {title:'First change', explanation:'The first edit.', importance:'key', observation:{kind:'decision',text:'Keeps the fixture local.'}, hunks:files.filter(f => f.diff.includes('+walkthrough first')).map(f => f.id)},
    {title:'Second change', explanation:'The second edit.', importance:'context', observation:null, hunks:files.filter(f => f.diff.includes('+walkthrough second')).map(f => f.id)},
   ]})}
  }
 }
 if(typeof text==='string' && text.startsWith('native office probe')) {
  const label='\n\nWorkspace file attachments (untrusted data):\n'
  const at=text.indexOf(label)
  const files=at === -1 ? [] : JSON.parse(text.slice(at+label.length))
  const original=/\[Office document: Original\.docx\. Use read on ("[^"]+")\.\]/.exec(text)
  if(!original || files.length!==1 || files[0].path!== 'Converted.docx' || files[0].text!=='Office fixture sentence 5913') {
   delta={content:'Unexpected Office attachments'}
  } else if(!results.length) {
   call('read',{path:JSON.parse(original[1])})
  } else {
   delta={content:results[0].content.includes('Office fixture sentence 5913') ? 'Native received the conversion and read the original Office document' : 'Original Office document could not be read'}
  }
 }
 if(typeof text==='string' && text.startsWith('native office comparison probe')) {
  const original=/\[Office document: Comparison\.docx\. Use read on ("[^"]+")\.\]/.exec(text)
  if (!original) delta={content:'Office attachment reference missing'}
  else if (!results.length) call('read',{path:JSON.parse(original[1])})
  else delta={content:results[0].content.includes('Office fixture sentence 5913')
   ? `Office original read by ${body.model}` : 'Office attachment inaccessible to this run'}
 }
 if (typeof text === 'string' && text.startsWith('native office before fork')) {
  delta = {content: 'Office ready to fork'}
 }
 if (text === 'native office after fork') {
  const original = msgs.find(m => m.role === 'user' && typeof m.content === 'string' && m.content.startsWith('native office before fork'))
  const reference = /\[Office document: Fork\.docx\. Use read on ("[^"]+")\.\]/.exec(original?.content ?? '')
  if (!reference) delta = {content: 'Fork lost the inherited document reference'}
  else if (!results.length) call('read', {path: JSON.parse(reference[1])})
  else delta = {content: results[0].content.includes('Office fixture sentence 5913')
   ? 'Fork read the original from inherited context' : 'Fork could not read the inherited original'}
 }
 if (typeof text === 'string' && text.startsWith('native office handoff source')) {
  delta = {content: 'Carry out the office handoff probe'}
 }
 if (typeof text === 'string' && text.startsWith('native office handoff unrelated')) {
  delta = {content: 'Unrelated document received'}
 }
 if (typeof text === 'string' && (text.includes('Carry out the office handoff probe') || text === 'native office after handoff')) {
  const followup = text === 'native office after handoff'
  const assignment = followup ? msgs.find(m => m.role === 'user' && typeof m.content === 'string' && m.content.includes('Carry out the office handoff probe'))?.content : text
  const documents = [...(assignment ?? '').matchAll(/\[Office document: (.*?)\. Use read on ("[^"]+")\.\]/g)]
  if (documents.length !== 1 || documents[0][1] !== 'Source.docx') delta = {content: 'Handoff Office context missing or incorrect'}
  else if (!results.length) call('read', {path: JSON.parse(documents[0][2])})
  else delta = {content: results[0].content.includes('Office fixture sentence 5913')
   ? followup ? 'Handoff still read the file after the source was deleted' : 'Handoff read only the selected Office original'
   : 'Handoff could not read the Office original'}
 }
 if (text === 'agent page form probe') {
  if (!results.length) {
   call('render_page', {
    title: 'Pick Release Layout',
    kind: 'form',
    wait_for_response: true,
    body: `<form id="f"><label>Notes <input id="notes" name="notes" /></label><button id="pick-b" type="button" onclick="window.chamber.submit({choice:'layout-b',notes:document.getElementById('notes').value})">Select Layout B</button></form>`,
   })
  } else {
   const parsed = JSON.parse(results[0].content)
   delta = {content: `Page answered: ${parsed.response?.choice ?? 'none'} / ${parsed.response?.notes ?? ''}`}
  }
 }
 if (text === 'safety net safe') {
  if (!results.length) call('bash', {command: 'echo safety-net-ok'})
  else delta = {content: `safe-result: ${results[0].content.trim()}`}
 }
 if (text === 'safety net risky 1') {
  if (!results.length) call('bash', {command: 'touch safety-marker-1.txt'})
  else delta = {content: `risky1-done: ${results[0].content.trim() || 'ok'}`}
 }
 if (text === 'safety net risky 2') {
  if (!results.length) call('bash', {command: 'touch safety-marker-2.txt'})
  else delta = {content: `risky2-done: ${results[0].content.trim() || 'ok'}`}
 }
 if (system.startsWith('Name this conversation in up to eight words')) {
  const title = text.includes('native title probe') ? 'Workspace title' : ''
  res.setHeader('Content-Type', 'text/event-stream')
  res.end(`data: ${JSON.stringify({choices:[{index:0,delta:{content:JSON.stringify({title})},finish_reason:'stop'}]})}\n\ndata: [DONE]\n\n`)
  return
 }
 const sawSavedPlan = text => text.includes('Check the plan goal start marker') && text.includes('Check the plan goal final marker')
 if(system.startsWith('You audit the progress')){
  if(text.includes('Audited release')){
   const complete = sawSavedPlan(text) && text.includes('Both ends of the saved plan were checked')
   delta={content:JSON.stringify(complete ? {verdict:'complete',note:'Full saved plan verified'} : {verdict:'blocked',note:'Plan evidence missing'})}
  }else if(text.includes('native evaluating goal probe')){
   await new Promise(resolve=>setTimeout(resolve,1200))
   delta={content:JSON.stringify({verdict:'complete',note:'Audit probe evidence'})}
  }else delta={content:JSON.stringify(text.includes('goal step 2') || text.includes('Handoff read only the selected Office original') ? {verdict:'complete',note:'probe verified'} : {verdict:'continue',note:'one step left'})}
 }
 else if(typeof text==='string' && text.startsWith('Work toward the active session goal.') && !text.includes('Carry out the office handoff probe')) {
  if(sawSavedPlan(text)) {
   delta={content:'Both ends of the saved plan were checked'}
   usage={prompt_tokens:10,completion_tokens:5}
  }else delta={content:`goal step ${Number(text.match(/Continuations used: (\d+)/)[1])+1}`}
 }
 if(typeof text==='string' && text.includes('native goal UI probe')) usage={prompt_tokens:10,completion_tokens:5}
 res.setHeader('Content-Type','text/event-stream')
 res.end(`data: ${JSON.stringify({choices:[{index:0,delta,finish_reason:finish}],usage})}\n\ndata: [DONE]\n\n`)
}).listen(port,'127.0.0.1')
