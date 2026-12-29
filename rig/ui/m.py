# обязательные моды мира: админка, карточка мира, вход без модов
import sys,os,json,shutil
st='/home/claude/rig/ui/state'; shutil.rmtree(st,ignore_errors=True); os.makedirs(st); sys.argv.append('--keep')
F=lambda i,n:{'project':i,'title':n,'version':'v','number':'1.3.2','dir':'mods','name':n+'.jar','url':'https://cdn.modrinth.com/x','sha512':'a'*128,'size':1,'needs':[],'pins':{},'bad':[]}
I=[('AAAA0000','Sodium'),('AAAA0001','Zoomify')]
json.dump({'fabric':'0.19.2','mods':[{'id':i,'slug':n.lower(),'title':n,'about':'','kind':'mod','on':False,'group':'other'} for i,n in I],'files':{i:F(i,n) for i,n in I}},open(st+'/mods.json','w'))
from base import *
def world(): return [w for s in json.load(open(st+'/camp.json' if os.path.exists(st+'/camp.json') else [st+'/'+f for f in os.listdir(st) if 'Остров' in open(st+'/'+f).read()][0]))['spaces'] for w in s['worlds'] if w['name']=='Остров'][0]
with P() as p:
    x=T(p); x.login(); g=x.g; g.set_viewport_size({'width':1106,'height':753}); E=lambda s,**k:g.locator('#edit '+s,**k); B=lambda n:E('.btn',has_text=re.compile('^'+n+'$')); W=lambda n=1300:g.wait_for_timeout(n); toast=lambda:print('  toast:',g.inner_text('#toast'))
    g.click('[data-tab=admin]'); W(1500); E('.camp .btn').nth(1).click(); W(300)
    B('НОВЫЙ МИР').click(); W(200); E('input').first.fill('Остров'); g.locator('#keep .btn.go').click(); g.wait_for_selector('#subs:visible',timeout=60000); W(3000)
    g.locator('#subs .chip',has_text='Моды').click(); W(1800); x.shot('must0'); x.sizes('must0')
    B('ДОБАВИТЬ').nth(0).click(); W(1500); toast(); B('ДОБАВИТЬ').nth(0).click(); W(1500); x.shot('must1'); x.sizes('must1'); print(world().get('must'))
    B('ДОБАВИТЬ').nth(0).click(); W(2500); print('no net:',E('.err').all_inner_texts()) 
    E('.tog').click(); W(1500); toast(); x.shot('must2'); print('off',world().get('mustOff'),E('.note').count()); E('.tog').click(); W(1500); toast(); print('off',world().get('mustOff'))
    B('УДАЛИТЬ').nth(1).click(); W(1500); toast(); print(world().get('must')); B('ДОБАВИТЬ').nth(0).click(); W(1500); x.logs and print(x.logs)
    g.click('#ahead .back'); W(300)
    kit=H+'/.local/share/lancamp/kit/FreesmLauncher'; os.remove(kit); open(kit,'w').write('#!/bin/sh\necho "$@" >> /home/claude/rig/ui/ran\n'); os.chmod(kit,0o755); open('ran','w').close()
    g.click('[data-tab=worlds]'); W(500); g.locator('#spacelist .spc',has_text='Сильвия').click(); g.wait_for_timeout(16000); c=g.locator('#list .card',has_text='Остров'); print(c.inner_text()); x.shot('w0')
    c.locator('.btn.go').click(); g.wait_for_timeout(45000); g.click('[data-tab=worlds]'); W(500); x.shot('w1'); x.sizes('w1'); print(c.inner_text()); g.click('[data-tab=camp]'); W(400); x.shot('w2'); x.sizes('w2')
    g.click('[data-tab=worlds]'); c.locator('.oops .btn').click(); g.wait_for_timeout(45000); g.click('[data-tab=worlds]'); W(500); print('after bare',c.locator('.oops').count(),open('ran').read().split('\n')); x.shot('w3'); print('errors',x.logs)
