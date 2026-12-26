import sys,re,subprocess,os,time,atexit,shutil,urllib.request as U
from playwright.sync_api import sync_playwright as P
R='/home/claude/rig/ui/'; os.chdir(R); H=R+'home'; shutil.rmtree(H,ignore_errors=True); os.makedirs(H+'/Downloads'); st=R+'state'
if '--keep' not in sys.argv: shutil.rmtree(st,ignore_errors=True)
os.makedirs(st,exist_ok=True)
no={'NO_PROXY':'*','no_proxy':'*'}
env={**os.environ,'HOME':H,'PATH':R+'stub:'+os.environ['PATH'],**no}; env.pop('DISPLAY',None)
op=U.build_opener(U.ProxyHandler({})).open
open('opened','w').close()
key=open('/home/claude/rig/key').read().strip()
ps=[subprocess.Popen(['/tmp/t/mock','/tmp/t/s3'],stdout=-3,stderr=-3),subprocess.Popen(['./mockd'],stdout=open('mock.log','w'),stderr=-2)]; time.sleep(1)
ps.append(subprocess.Popen(['./linkd'],env={**os.environ,**no,'DRASL_URL':'http://127.0.0.1:9097','DRASL_TOKEN':'x','LINK_SECRET':'s'*32,'ELY_CLIENT_ID':'a','ELY_CLIENT_SECRET':'b','STATE_DIRECTORY':st,'PELICAN_URL':os.environ.get('PURL','http://127.0.0.1:8088'),'PELICAN_KEY':key},stdout=open('link.log','w'),stderr=-2))
ps.append(subprocess.Popen(['./lancamp'],env=env,stdout=open('app.log','w'),stderr=-2)); atexit.register(lambda:[p.kill() for p in ps])
op('http://127.0.0.1:9097/set?s=a.png&camp=1'); time.sleep(2); urls=lambda:open('opened').read().split()
fit='()=>{const h=innerHeight,w=innerWidth;return [...document.querySelectorAll(".board,#title,#rail,.savebar,.bubble,#spacetop,.pin .tag")].filter(e=>e.offsetParent!==null||getComputedStyle(e).position==="fixed"&&e.offsetHeight).map(e=>[e.className||e.id,e.getBoundingClientRect()]).filter(([n,r])=>r.height&&(r.bottom>h+1||r.right>w+1||r.top<-1||r.left<-1)).map(([n,r])=>n+" "+[r.left,r.top,r.right,r.bottom].map(Math.round))}'
side='()=>[...document.querySelectorAll(".body,#gate .in,#spacelist,.card,.tile,.wrow,.find")].filter(e=>e.offsetParent&&e.scrollWidth>e.clientWidth+1).map(e=>e.className+" "+e.scrollWidth+">"+e.clientWidth+" "+e.innerText.slice(0,40))'
S=[(1106,753),(1280,840),(1120,760),(1093,570),(820,560),(1280,650),(1920,1030),(2560,1390)]
class T:
    def __init__(s,p,lang='ru'):
        s.b=p.chromium.launch(executable_path='/usr/bin/google-chrome',args=['--no-sandbox','--no-proxy-server']); s.g=s.b.new_page(viewport={'width':1120,'height':760}); s.logs=[]; s.lang=lang
        s.g.add_init_script('window.lcWindow=a=>Promise.resolve(a==="frame"||a==="max")'); s.g.set_default_timeout(20000)
        s.g.on('pageerror',lambda e:s.logs.append(str(e))); s.g.on('console',lambda m:m.type=='error' and s.logs.append(m.text)); s.n=0
    def login(s):
        g=s.g; g.goto(urls()[0]); g.click('[data-do=install]'); g.wait_for_selector('#new:visible'); g.click('#local'); g.fill('#u','moonlever'); g.fill('#p','good'); g.click('#sbtn'); g.wait_for_selector('#adminbtn:visible')
        kit=H+'/.local/share/lancamp/kit/instances/LANCamp/'; os.makedirs(kit,exist_ok=True); open(kit+'mmc-pack.json','w').write('{"components":[{"uid":"net.minecraft","version":"26.4.1"}],"formatVersion":1}')
        g.wait_for_timeout(800)
    def shot(s,name):
        g=s.g; g.wait_for_timeout(300)
        if s.lang=='ru':
            bad=[x for x in g.evaluate('''()=>{const o=[];const w=document.createTreeWalker(document.body,4);while(w.nextNode()){const n=w.currentNode,p=n.parentElement;if(p.tagName!='SCRIPT'&&p.offsetParent&&!p.closest(".log")&&n.data.trim())o.push(n.data.trim())}return o}''') if re.search('[A-Za-z]{3}',x) and not re.search('[а-яё]',x,re.I)]; print(name,'EN:',[b for b in bad if len(b)<40][:12])
        print('   cut:',g.evaluate('''()=>[...document.querySelectorAll('button,h1,h2,.cap')].filter(e=>e.offsetParent&&e.scrollWidth>e.clientWidth+1).map(e=>e.textContent)'''))
        g.screenshot(path=f's-{name}.png'); s.n+=1
    def sizes(s,name):
        old=s.g.viewport_size
        g=s.g
        for w,h in S:
            g.set_viewport_size({'width':w,'height':h}); g.wait_for_timeout(150); a,c=g.evaluate(fit),g.evaluate(side)
            if a or c: print('  !',name,w,h,'out:',a,'side:',c)
        g.set_viewport_size(old); g.wait_for_timeout(120)
