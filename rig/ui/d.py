from base import *
import json,zipfile,random
def dbg(): return json.load(op('http://127.0.0.1:8089/debug'))
r=random.Random(1)
with zipfile.ZipFile('Castle.zip','w') as z:
    z.writestr('Замок/level.dat','NEW'); 
    for i in range(14): z.writestr(f'Замок/region/r.0.{i}.mca',r.randbytes(5<<20))
with zipfile.ZipFile('bad.zip','w') as z: z.writestr('a.txt','x')
open('Own.jar','wb').write(b'PK'*3000)
with P() as p:
    x=T(p); x.login(); g=x.g; g.set_viewport_size({'width':1106,'height':753}); E=lambda s:g.locator('#edit '+s)
    g.click('[data-tab=admin]'); g.wait_for_timeout(1500); E('.camp .btn').nth(1).click(); g.wait_for_timeout(300); x.shot('space'); x.sizes('space')
    # несохранённое
    E('.chip',has_text='x') if 0 else None
    g.locator('#edit .chip',has_text='Alex').click(); g.locator('#edit input').first.fill('Друзья'); print('bar:',g.inner_text('#keep')); g.click('#ahead .back'); g.wait_for_timeout(200); x.shot('ask'); print('ask:',g.inner_text('#keep'))
    g.locator('#keep .btn.go').click(); g.wait_for_timeout(1500); print('left to list:',g.locator('#edit h2').all_inner_texts()[:3], g.is_visible('#keep'))
    E('.camp .btn').nth(1).click(); g.wait_for_timeout(200); print('saved:',g.locator('#edit .chip[aria-pressed=true]').all_inner_texts()); 
    g.locator('#edit .chip',has_text='steve').click(); g.locator('#keep .btn').first.click(); g.wait_for_timeout(200); print('undone:',g.locator('#edit .chip[aria-pressed=true]').all_inner_texts(),g.inner_text('#keep'))
    # новый мир
    g.locator('#edit .btn',has_text='НОВЫЙ МИР').click(); g.wait_for_timeout(200); x.shot('new'); x.sizes('new'); E('input').first.fill('Остров'); E('.pick button').first.click(); g.locator('#keep .btn.go').click(); g.wait_for_selector('.todo'); x.shot('build')
    g.wait_for_selector('#subs:visible',timeout=60000); g.wait_for_timeout(3000); x.shot('over'); x.sizes('over')
    # игроки
    sub=lambda n:(g.locator('#subs .chip',has_text=n).click(),g.wait_for_timeout(1500))
    sub('Игроки'); x.shot('players'); x.sizes('players')
    row=lambda n:g.locator('#edit .card',has=g.locator('h2',has_text=re.compile('^'+n+'$')))
    row('Player7').locator('.btn',has_text='ОПКУ').click(); g.wait_for_timeout(1500); row('Player7').locator('.btn',has_text='КИК').click(); g.fill('.why input','афк'); g.keyboard.press('Enter'); g.wait_for_timeout(1500); row('Player7').locator('.btn',has_text='ЕЩЁ').click(); g.wait_for_timeout(200); x.shot('players2'); row('Player7').locator('.chip',has_text='ко мне').click(); g.wait_for_timeout(1200)
    w=[s for s in dbg().values() if s['port']!=25566][0]; print('log',[l.split('command: ')[1] for l in w['files']['/logs/latest.log'].split('\n') if 'command' in l])
    # плагины
    sub('Плагины'); x.shot('plugins'); x.sizes('plugins')
    with g.expect_file_chooser() as fc: g.locator('#edit .btn',has_text='СВОЙ .JAR').click()
    fc.value.set_files('Own.jar'); g.wait_for_selector('.note'); g.wait_for_timeout(1500); x.shot('plugins2'); print('jar',[k for k in [s for s in dbg().values() if s['port']!=25566][0]['files'] if 'plugins' in k])
    # карта
    sub('Карта'); x.shot('map')
    with g.expect_file_chooser() as fc: g.locator('#edit .btn.go').click()
    fc.value.set_files('bad.zip'); g.wait_for_timeout(200); g.locator('#edit .btn.go').click(); g.wait_for_selector('#edit .err'); print('bad:',g.inner_text('#edit .err'))
    with g.expect_file_chooser() as fc: g.locator('#edit .btn.go').click()
    fc.value.set_files('Castle.zip'); g.wait_for_timeout(200); x.shot('map2'); g.locator('#edit .btn.go').click(); seen=[]
    for i in range(300):
        g.wait_for_timeout(250)
        try: q=g.locator('.going p').first.inner_text(timeout=200)
        except Exception: q=''
        if q and (not seen or seen[-1]!=q): seen.append(q)
        if len(seen)==2: g.screenshot(path='s-map3.png')
        if g.is_visible('#toast') and 'Карта на месте' in g.inner_text('#toast'): break
    print(seen); g.wait_for_timeout(2500); x.shot('map4'); x.sizes('map')
    f=[s for s in dbg().values() if s['port']!=25566][0]['files']; print('server',f.get('/world/level.dat'),len([k for k in f if k.startswith('/world/region')]),[k for k in f if 'lancamp' in k], os.listdir(H+'/.local/share/lancamp'))
    print(open('wings.log').read() if 0 else [l for l in open('/home/claude/rig/wings.log').read().split('\n') if 'upload' in l and 'part' in l])
    sub('Настройки'); x.shot('wset'); x.sizes('wset'); g.locator('#edit .pick button',has_text='3 ГБ').click(); g.locator('#keep .btn.go').click(); g.wait_for_timeout(1500); print('toast',g.inner_text('#toast'),g.inner_text('#keep'))
    g.click('#ahead .back'); g.wait_for_timeout(300); g.click('#ahead .back'); g.wait_for_timeout(300)
    # снять одобрение
    g.click('[data-part=mod]'); g.wait_for_selector('#shop .pager'); g.wait_for_timeout(300); print('mods',set(g.locator('#shop .m .btn').all_inner_texts()))
    # камера и интерфейс порознь
    g.click('[data-tab=settings]'); L='()=>[scale,lens.n,document.getElementById("camout").textContent]'; print('start',g.evaluate(L)); g.click('#closer'); g.wait_for_timeout(150); print('closer',g.evaluate(L)); g.click('#smaller'); g.click('#smaller'); g.wait_for_timeout(150); print('ui smaller',g.evaluate(L)); x.shot('settings'); g.click('[data-tab=camp]'); x.shot('near'); g.click('[data-tab=settings]'); 
    while g.is_enabled('#farther'): g.click('#farther'); g.wait_for_timeout(60)
    print('far',g.evaluate(L)); print('errors',x.logs)
