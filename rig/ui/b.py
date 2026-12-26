from base import *
with P() as p:
    x=T(p); x.login(); g=x.g
    g.wait_for_timeout(800); x.shot('camp')
    for w,h in S+[(1000,640)]:
        g.set_viewport_size({'width':w,'height':h}); g.wait_for_timeout(200); g.screenshot(path=f'c-{w}.png')
    g.set_viewport_size({'width':1120,'height':760})
    g.click('[data-tab=admin]'); g.wait_for_timeout(1500)
    q=g.locator('#edit .wrow .btn',has_text=re.compile('^ВЫКЛЮЧИТЬ')); 
    if q.count(): q.click(); g.wait_for_timeout(700); print('off:',g.locator('#edit .wrow .state').all_inner_texts()); g.wait_for_selector('#edit .wrow .btn.go',timeout=40000)
    g.locator('#edit .wrow .btn.go').click(); g.wait_for_timeout(900); print('silvia:',g.locator('#edit .wrow .state').all_inner_texts())
    g.wait_for_timeout(11000); print('silvia:',g.locator('#edit .wrow .state').all_inner_texts())
    # новое пространство и мир при сервере без предела
    g.fill('#edit .said input','Работа'); g.click('#edit .said .btn'); g.wait_for_selector('#edit .chips input'); g.wait_for_timeout(400)
    g.fill('#edit .chips input','Guest2'); g.keyboard.press('Enter'); g.wait_for_timeout(900); print('focus back',g.evaluate('document.activeElement.placeholder')); g.locator('#edit .chip',has_text='Alex').click(); g.wait_for_timeout(800); x.shot('newspace')
    print('sees',op('http://127.0.0.1:25590/worlds?player=alex').read().decode())
    g.locator('#edit .btn.go',has_text='НОВЫЙ МИР').click(); g.fill('#edit input','Второй'); g.locator('#edit .btn.go').click(); g.wait_for_selector('.todo .bad',timeout=30000); x.shot('halt')
    # размер Сильвии, перезапуск, продолжить
    g.click('#edit .link'); g.wait_for_timeout(300); g.click('#edit .link'); g.wait_for_timeout(400); print([b for b in g.locator('#edit .open b').all_inner_texts()])
    g.locator('#edit .open',has=g.locator('b',has_text='Сильвия')).click(); g.wait_for_timeout(1500)
    g.locator('#edit .pick button',has_text='3 ГБ').click(); g.wait_for_timeout(1500); print('toast',g.inner_text('#toast')); 
    g.fill('#edit .said .inp >> nth=0','say Привет'); g.locator('#edit .btn',has_text='ОТПРАВИТЬ').click(); g.wait_for_timeout(2000); print('log',g.inner_text('.log')[-60:])
    g.locator('#edit .btn',has_text='БЭКАП').click(); g.wait_for_timeout(6000); g.locator('#edit').evaluate('e=>e.scrollTop=0'); x.shot('world'); g.locator('#edit').evaluate('e=>e.scrollTop=e.scrollHeight'); x.shot('world2'); x.sizes('world2')
    g.click('#edit .tog'); g.wait_for_timeout(3500); U2=json=None
    import json; d=json.load(op('http://127.0.0.1:8089/debug')); print('whitelist',[ [n['name'] for n in json.loads(s['files'].get('/whitelist.json','[]'))] for s in d.values()], [('white-list=true' in s['files'].get('/server.properties','')) for s in d.values()])
    g.locator('#edit').evaluate('e=>e.scrollTop=0'); g.click('#edit .link'); g.wait_for_timeout(300); g.click('#edit .link'); g.wait_for_timeout(300); g.locator('#edit .open',has=g.locator('b',has_text='Второй')).click(); g.click('#edit .btn.go'); 
    for i in range(40):
        g.wait_for_timeout(500)
        if not g.is_visible('.todo') or g.is_visible('.todo .bad'): break
    print('second',g.is_visible('.tiles')); g.wait_for_timeout(1200)
    g.locator('#edit').evaluate('e=>e.scrollTop=e.scrollHeight'); g.wait_for_timeout(300); b=g.locator('#edit .btn',has_text='НАВСЕГДА'); print('locked',b.is_disabled()); g.locator('#edit .set .said input').fill('второй'); b.click(); g.wait_for_selector('#edit .fields'); g.wait_for_timeout(500); print('after delete',g.locator('#edit .wrow').count()); g.locator('#edit').evaluate('e=>e.scrollTop=e.scrollHeight'); g.locator('#edit .btn',has_text='УБРАТЬ ПРОСТР').click(); g.wait_for_timeout(900); g.locator('#edit').evaluate('e=>e.scrollTop=e.scrollHeight'); x.shot('list2')
    print(open('link.log').read()[-1800:]); print('errors',x.logs)
