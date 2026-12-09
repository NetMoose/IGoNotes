const path=require('path');
const {chromium}=require(path.join(process.env.IGONOTES_TABS_REPO || '/home/netmoose/work/go/src/IGoNotes','extensions/webclipper/node_modules/playwright-core'));
const fs=require('fs'),{spawn}=require('child_process');
if (!fs.existsSync('/home/netmoose/.igonotes-tabs-isolated')) throw Error('Run only in the documented isolated bwrap home');
const watchdog=setTimeout(()=>process.exit(124),120000);
const root=process.env.IGONOTES_TABS_RUN_ROOT || '/tmp/igonotes-tabs-acceptance';fs.mkdirSync(root+'/config',{recursive:true});fs.mkdirSync(root+'/base',{recursive:true});fs.mkdirSync(root+'/other',{recursive:true});fs.writeFileSync(root+'/other/other.md','# Другая база');
for(let i=1;i<=50;i++)fs.writeFileSync(root+'/base/note-'+i+'.md','# Заметка '+i+'\n\nПоиск вкладок. Тестовая запись номер '+i+'\n\n'+('строка содержимого '+i+'\n').repeat(i<3?8000:80));
const pixel=Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Y9ZQmcAAAAASUVORK5CYII=','base64');
fs.appendFileSync(root+'/base/note-1.md','\n\n![synthetic](data:image/png;base64,'+Buffer.concat([pixel,Buffer.alloc(1024*1024)]).toString('base64')+')');
fs.writeFileSync(root+'/config/config.json',JSON.stringify({bases:[{name:'test',path:root+'/base',auto_sync:false},{name:'other',path:root+'/other',auto_sync:false}],current_base:'test',setup_completed:true}));
function startServer(){const process=spawn('/tmp/igonotes-tabs-api',['--config',root+'/config','--port','19876','--no-browser'],{stdio:['pipe','pipe','pipe']});process.stdout.on('data',d=>fs.appendFileSync(root+'/server.log',d));process.stderr.on('data',d=>fs.appendFileSync(root+'/server.log',d));return process}
let server=startServer();
const errors=[];const wait=ms=>new Promise(r=>setTimeout(r,ms));
(async()=>{let ready=false;for(let i=0;i<100;i++){try{const r=await fetch('http://127.0.0.1:19876/api/info');if(r.ok){ready=true;break}}catch{}await wait(100)}if(!ready)throw Error('server not ready');
const browser=await chromium.launch({executablePath:process.argv[2]||'/usr/bin/chromium',headless:true,timeout:15000,args:['--no-sandbox','--disable-background-networking']});
try{let page=await browser.newPage();page.on('pageerror',e=>errors.push(e.message));page.on('response',r=>{if(r.status()>=400)console.log('HTTP',r.status(),r.url())});
await page.goto('http://127.0.0.1:19876');page.setDefaultTimeout(10000);
await page.evaluate(async()=>{const {base_token}=await fetch('/api/workspace').then(r=>r.json());await fetch('/api/workspace',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({base_token,workspace:{version:1,tabs:[],active_tab_id:'',last_ordinary_note_tab_id:'',search:{query:'',page:0,scroll:0}}})})});
await page.reload();await page.getByRole('button',{name:'note-1',exact:true}).click();await page.locator('.cm-content').waitFor();console.log('opened1');
await page.getByRole('tab',{name:'note-1.md',exact:true}).click({button:'right'});await page.getByRole('menuitem',{name:'Закрепить',exact:true}).click();
await page.getByRole('button',{name:'note-2',exact:true}).click();await page.getByRole('tab',{name:'note-2.md',exact:true}).waitFor();console.log('pinned/new',await page.getByRole('tab').count());
await page.getByRole('button',{name:'note-3',exact:true}).click();await page.getByRole('tab',{name:'note-3.md',exact:true}).waitFor();if(await page.getByRole('tab').count()!==2)throw Error('replace failed');
await page.getByRole('button',{name:'Открыть поиск',exact:true}).click();await page.getByRole('searchbox').fill('вкладок');await page.getByRole('list',{name:'Результаты поиска'}).getByRole('button').filter({hasText:'note-4.md'}).first().click();await page.getByRole('tab',{name:'note-4.md',exact:true}).waitFor();console.log('search located');
await wait(600);console.log('snapshot',JSON.stringify(await page.evaluate(()=>fetch('/api/workspace').then(r=>r.json()))));
await page.reload();await page.getByRole('tab',{name:'note-4.md',exact:true}).waitFor();console.log('restored',await page.getByRole('tab').count());await page.locator('.cm-content').focus();if(await page.evaluate(()=>window.getSelection().toString())!=='вкладок')throw Error('selection not restored');
await page.getByRole('tab',{name:'Поиск',exact:true}).click();if(await page.getByRole('searchbox').inputValue()!=='вкладок')throw Error('query lost');
// Persisted state survives backend restart, not just a page reload.
await new Promise(resolve=>{server.once('exit',resolve);server.kill('SIGTERM')});server=startServer();
for(let i=0;i<100;i++){try{if((await fetch('http://127.0.0.1:19876/api/info')).ok)break}catch{}await wait(100)}
await page.reload();await page.getByRole('tab',{name:'Поиск',exact:true}).waitFor();if(await page.getByRole('searchbox').inputValue()!=='вкладок')throw Error('restart query lost');
// Actual settings, pinned editing and context commands.
await page.getByRole('tab',{name:/note-1.md/}).click();await page.locator('.cm-content').click();await page.keyboard.press('Control+Home');await page.keyboard.type('Pinned edit\n');await page.getByRole('button',{name:'Сохранить',exact:true}).click();await page.waitForFunction(()=>document.querySelector('[aria-label="Путь открытой заметки"]')?.textContent.trim()==='note-1.md');
await page.getByRole('tab',{name:/note-1.md/}).click({button:'right'});if(await page.getByRole('menuitem',{name:'Закрыть',exact:true}).isEnabled())throw Error('pinned close enabled');await page.keyboard.press('Escape');
await page.getByRole('button',{name:'Открыть настройки',exact:true}).click();await page.getByRole('tab',{name:'Вкладки',exact:true}).click();await page.getByLabel('Количество открытых заметок',{exact:true}).fill('2');await page.getByRole('button',{name:'Сохранить',exact:true}).click();await page.getByText('Настройка сохранена',{exact:true}).waitFor();await page.getByRole('button',{name:'Назад к заметкам',exact:true}).click();
await page.getByRole('button',{name:'note-5',exact:true}).click({button:'right'});await page.getByRole('menuitem',{name:'Открыть в новой вкладке',exact:true}).click();await page.getByRole('tab',{name:'note-5.md',exact:true}).waitFor();await page.getByRole('status').filter({hasText:'Открыто много заметок'}).waitFor();
await page.getByRole('tab',{name:'note-5.md',exact:true}).press('Home');await page.waitForFunction(()=>document.querySelector('[aria-label="Путь открытой заметки"]')?.textContent.trim()==='note-1.md');
await page.getByRole('button',{name:'Закрыть note-5.md',exact:true}).click();await page.getByRole('tab',{name:'note-5.md',exact:true}).waitFor({state:'detached'});await wait(600);
await page.getByRole('button',{name:'Предварительный просмотр',exact:true}).click();await page.locator('.prose').waitFor();await wait(600);await page.reload();await page.locator('.prose').waitFor();console.log('preview mode restored');
// Two bases keep independent workspaces.
await page.getByRole('button',{name:'Открыть настройки',exact:true}).click();await page.getByRole('article',{name:'База other',exact:true}).getByRole('button',{name:'Открыть',exact:true}).click();await page.getByRole('button',{name:'other',exact:true}).click();await page.getByRole('tab',{name:'other.md',exact:true}).waitFor();
await page.getByRole('button',{name:'Открыть настройки',exact:true}).click();await page.getByRole('article',{name:'База test',exact:true}).getByRole('button',{name:'Открыть',exact:true}).click();await page.getByRole('tab',{name:/note-1.md/}).waitFor();if(await page.getByRole('tab',{name:'other.md',exact:true}).count())throw Error('bases mixed');await wait(600);
// An independent Chrome process restores the server set but receives no live changes.
const secondBrowser=await chromium.launch({executablePath:'/opt/google/chrome/chrome',headless:true,timeout:15000,args:['--no-sandbox','--disable-background-networking']});
try{const second=await secondBrowser.newPage();await second.goto('http://127.0.0.1:19876');await second.getByRole('tab',{name:/note-1.md/}).waitFor();const before=await second.getByRole('tab').count();await page.getByRole('button',{name:'note-6',exact:true}).click({button:'right'});await page.getByRole('menuitem',{name:'Открыть в новой вкладке',exact:true}).click();await page.getByRole('tab',{name:'note-6.md',exact:true}).waitFor();await wait(600);if(await second.getByRole('tab').count()!==before)throw Error('unexpected live sync');await second.reload();await second.getByRole('tab',{name:'note-6.md',exact:true}).waitFor()}finally{await secondBrowser.close()}
await wait(600);
const measurements=[];
for(const count of [20,21,50]){
await page.evaluate(async count=>{const {base_token}=await fetch('/api/workspace').then(r=>r.json());const tabs=Array.from({length:count},(_,i)=>({id:'n'+(i+1),type:'note',path:'note-'+(i+1)+'.md',pinned:false}));const r=await fetch('/api/workspace',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({base_token,workspace:{version:1,tabs,active_tab_id:'n1',last_ordinary_note_tab_id:'n1',search:{query:'',page:0,scroll:0}}})});if(!r.ok)throw Error('seed snapshot failed')},count);
page=await browser.newPage();page.on('pageerror',e=>errors.push(e.message));let noteLoads=0;page.on('request',r=>{if(r.url().includes('/api/note?'))noteLoads++});await page.goto('http://127.0.0.1:19876');await page.locator('.cm-content').waitFor();await page.waitForFunction(()=>document.querySelector('[aria-busy="false"] .cm-content'));await wait(300);if(noteLoads!==1)throw Error('eager restore '+noteLoads);
await page.evaluate(()=>{window.longTasks=[];new PerformanceObserver(list=>window.longTasks.push(...list.getEntries().map(e=>e.duration))).observe({type:'longtask',buffered:true})});
const lazy={tabs:await page.getByRole('tab').count(),noteLoads,heap:await page.evaluate(()=>performance.memory?.usedJSHeapSize??null)};
const switches=[];for(let i=2;i<=count;i++){const start=performance.now();await page.getByRole('tab',{name:'note-'+i+'.md',exact:true}).click();await page.waitForFunction(path=>document.querySelector('[aria-label="Путь открытой заметки"]')?.textContent.trim()===path,'note-'+i+'.md');await page.waitForFunction(()=>document.querySelector('[aria-busy="false"] .cm-content'));switches.push(performance.now()-start)}
const visited={tabs:await page.getByRole('tab').count(),heap:await page.evaluate(()=>performance.memory?.usedJSHeapSize??null),switchMedianMs:[...switches].sort((a,b)=>a-b)[Math.floor(switches.length/2)],switchMaxMs:Math.max(...switches),editors:await page.locator('.cm-editor').count(),longTasks:await page.evaluate(()=>window.longTasks)};
if(visited.editors!==1)throw Error('multiple editors');measurements.push({count,lazy,visited});
}
await page.getByRole('tab',{name:'note-1.md',exact:true}).click();await page.getByRole('button',{name:'Предварительный просмотр',exact:true}).click();await page.locator('.prose').waitFor();await page.getByRole('tab',{name:'note-50.md',exact:true}).click();await page.waitForFunction(()=>document.querySelector('[aria-label="Путь открытой заметки"]')?.textContent.trim()==='note-50.md');await page.waitForFunction(()=>document.querySelector('[aria-busy="false"] .cm-content'));if(await page.locator('.prose').count())throw Error('inactive preview retained');
await page.setViewportSize({width:640,height:800});await wait(100);await page.screenshot({path:root+'/narrow.png'});
const activeBounds=await page.getByRole('tab',{name:'note-50.md',exact:true}).boundingBox();if(activeBounds.x<0||activeBounds.x+activeBounds.width>640)throw Error('active tab not revealed on resize');
console.log('errors',errors);if(errors.length)throw Error(errors.join(';'));const report={browser:await browser.version(),errors,passed:true,measurements,corpusBytes:notesSize()};console.log(JSON.stringify(report));fs.writeFileSync(root+'/smoke.json',JSON.stringify(report,null,2));
}finally{await browser.close()}})().catch(e=>{console.error(e);process.exitCode=1}).finally(()=>{clearTimeout(watchdog);server.kill('SIGTERM')});
function notesSize(){return fs.readdirSync(root+'/base').reduce((n,f)=>n+fs.statSync(root+'/base/'+f).size,0)}
