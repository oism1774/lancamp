# каталог плагинов: все версии игры и выбор сборки
from base import *
import json
sent=[]; must=[]
def camp(route):
    d=json.loads(route.request.post_data or '{}')
    if d.get('op')=='world.must': sent.append(d); must.append(d['text']); return route.fulfill(json={})
    if d.get('op')!='plugin.add': return route.continue_()
    sent.append(d); route.fulfill(json={'ok':True,'number':'1.2.5','upto':'26.2'} if d.get('act') else {'number':'1'})
with P() as p:
    def world(route): # как будто на сервере стоят два плагина с модами и один свой
        r=route.fetch(); d=r.json()
        if 'plugins' in d: d['plugins']=[{'project':'AAAA0000','slug':'patpat','title':'PatPat [Mod & Plugin]','version':'v7','number':'1.2.5','file':'a.jar','size':900000,'dir':'PatPat'},{'project':'AAAA0001','slug':'x','title':'Chunky','version':'v1','number':'1','file':'b.jar','size':900000,'dir':''},{'project':'','slug':'','title':'Own','version':'','number':'','file':'c.jar','size':900000,'dir':''}]; d['must']=must
        route.fulfill(json=d)
    x=T(p); x.login(); g=x.g; g.set_viewport_size({'width':1106,'height':753}); E=lambda s,**k:g.locator('#edit '+s,**k); W=lambda n=1300:g.wait_for_timeout(n)
    g.route(re.compile('/camp$'),camp); g.route(re.compile('/campworld'),world); asks=[]; g.on('request',lambda r:'browse' in r.url and asks.append(r.url.split('?')[1]))
    g.click('[data-tab=admin]'); W(1500); E('.camp .btn').nth(1).click(); W(300)
    E('.btn',has_text='НОВЫЙ МИР').click(); W(200); E('input').first.fill('Остров'); g.locator('#keep .btn.go').click(); g.wait_for_selector('#subs:visible',timeout=60000); W(3000)
    g.locator('#subs .chip',has_text='Плагины').click(); W(1800); x.shot('v0'); x.sizes('v0'); print(asks[-1:])
    E('.chip',has_text='Только под нашу').click(); W(900); print(asks[-1:]); E('.chip',has_text='Все версии').click(); W(900); print(asks[-1:])
    c=E('.shelf .card').nth(1); c.locator('.btn',has_text='ВЕРСИИ').click(); W(1200); c.scroll_into_view_if_needed(); print(c.locator('.build').count(),c.locator('.build').nth(1).inner_text()); W(200); x.shot('v1'); x.sizes('v1')
    b=c.locator('.builds'); b.evaluate('e=>e.scrollTop=200'); W(9500); print('scroll',b.evaluate('e=>e.scrollTop'))
    c.locator('.build .btn').nth(9).click(); W(1500); print('toast',g.inner_text('#toast')); print(sent, 'open',E('.builds').count()); x.shot('v2')
    b=E('.btn',has_text='ПОСТАВИТЬ МОД ВСЕМ'); print('mods',b.count()); b.first.scroll_into_view_if_needed(); x.shot('v3'); x.sizes('v3'); b.first.click(); W(1500); print(must,g.inner_text('#toast'),b.count()); x.shot('v4')
    E('.card .btn',has_text='ВЕРСИИ').first.click(); W(900); x.shot('v5'); x.sizes('v5'); print('errors',x.logs)
