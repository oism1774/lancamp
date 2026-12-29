# файлы сервера и правила мира
from base import *
import json,zipfile
def dbg(): return [s for s in json.load(op('http://127.0.0.1:8089/debug')).values() if s['port']!=25566][0]
def fs(): return dbg()['files']
with zipfile.ZipFile('pack.zip','w') as z: z.writestr('inner/a.txt','hello')
open('note.txt','w').write('раз'); long='длинное-имя-'*8+'.txt'; open(long,'w').write('x')
with P() as p:
    x=T(p); x.login(); g=x.g; g.set_viewport_size({'width':1106,'height':753}); E=lambda s,**k:g.locator('#edit '+s,**k); B=lambda n:E('.btn',has_text=re.compile('^'+n+'$'))
    toast=lambda:print('  toast:',g.inner_text('#toast')); W=lambda n=1300:g.wait_for_timeout(n)
    g.click('[data-tab=admin]'); W(1500); E('.camp .btn').nth(1).click(); W(300)
    B('НОВЫЙ МИР').click(); W(200); E('input').first.fill('Остров'); g.locator('#keep .btn.go').click(); g.wait_for_selector('#subs:visible',timeout=60000); W(3000)
    sub=lambda n:(g.locator('#subs .chip',has_text=n).click(),W(1500)); row=lambda n:E('.frow',has=g.locator('b',has_text=re.compile('^'+re.escape(n)+'$')))
    x.sizes('subs'); sub('Файлы'); x.shot('files'); x.sizes('files'); print(E('.frow').all_inner_texts())
    B('НОВАЯ ПАПКА').click(); g.keyboard.type('Мои'); g.keyboard.press('Enter'); W(2500); g.screenshot(path='s-dbg.png'); row('Мои').locator('.open').click(); W(); x.shot('empty'); print('path',g.inner_text('.crumbs'))
    def up(f):
        with g.expect_file_chooser() as c: B('ЗАГРУЗИТЬ').click()
        c.value.set_files(f)
    up('pack.zip'); W(2500); toast(); row('pack.zip').locator('.btn').click(); W(200); x.shot('more'); x.sizes('more')
    B('РАСПАКОВАТЬ СЮДА').click(); W(); toast(); print(E('.frow b').all_inner_texts()); up('note.txt'); W(2500); up('note.txt'); W(300); x.shot('over'); B('ЗАМЕНИТЬ').click(); W(2500); up(long); W(2500); x.sizes('long')
    row('pack.zip').locator('.btn').click(); B('СКАЧАТЬ').click(); W(1500); toast(); B('СКАЧАТЬ').click(); W(1500); toast(); d=H+'/Downloads'; print(os.listdir(d), open(d+'/pack.zip','rb').read()==open('pack.zip','rb').read())
    B('ПЕРЕИМЕНОВАТЬ').click(); W(200); x.shot('rename'); g.keyboard.type('набор'); g.keyboard.press('Enter'); W(); print(E('.frow b').all_inner_texts())
    row('набор.zip').locator('.btn').click(); B('УДАЛИТЬ').click(); W(200); x.shot('delete'); x.sizes('delete'); B('УДАЛИТЬ').first.click(); W(); toast(); print([k for k in fs() if 'Мои' in k])
    # правка
    row('note.txt').locator('.open').click(); W(); ed=g.locator('.editor'); print('text',ed.input_value(),g.inner_text('#keep')); x.shot('edit'); x.sizes('edit')
    ed.fill('\n'.join(f'строка {i}: значение' for i in range(200))); ed.evaluate('e=>e.scrollTop=900'); W(9500); print('scroll kept',ed.evaluate('e=>e.scrollTop'),g.inner_text('#keep')); x.shot('edit2'); x.sizes('edit2')
    g.click('#ahead .back'); W(200); print('ask',g.inner_text('#keep')); ed.focus(); g.keyboard.press('Control+s'); W(1800); toast(); print('saved',fs()['/Мои/note.txt'][:20],'| now',g.inner_text('.crumbs')); x.shot('after')
    if not g.locator('.editor').count(): row('note.txt').locator('.open').click(); W()
    ed=g.locator('.editor'); ed.fill('два'); g.locator('#keep .btn.go').click(); W(1800); ed.fill('три'); g.locator('#keep .btn.go').click(); W(1800); print('twice',fs()['/Мои/note.txt']); ed.fill('ч'); g.locator('#keep .btn').first.click(); W(300); print('undo',ed.input_value())
    g.click('#ahead .back'); W(); g.click('#ahead .back'); W(); print('root',g.inner_text('.crumbs'))
    # мир включён - его папку трогать нельзя; server.properties не ломается
    row('server.properties').locator('.open').click(); W(); ed=g.locator('.editor'); ed.fill(ed.input_value().replace('online-mode=true','online-mode=false')); g.locator('#keep .btn.go').click(); W(1500); print('err',E('.err').all_inner_texts()); x.shot('err'); g.locator('#keep .btn').first.click(); g.click('#ahead .back'); W()
    # правила
    sub('Настройки'); x.shot('rules'); E('.card',has_text='ПРАВИЛА').scroll_into_view_if_needed(); W(200); x.shot('rules2'); x.sizes('rules')
    c=E('.card',has_text='ПРАВИЛА МИРА'); c.locator('.pick button',has_text='ТЯЖЁЛАЯ').click(); print(g.inner_text('#keep')); g.locator('#keep .btn.go').click(); W(2000); toast(); print([l for l in fs()['/server.properties'].split('\n') if 'diff' in l or 'online' in l], c.locator('[aria-pressed=true]').all_inner_texts()); x.shot('rules3')
    # из плагина - в его настройки
    U.urlopen; r=U.Request('http://127.0.0.1:8088/api/client/servers/'+[k for k,v in json.load(op('http://127.0.0.1:8089/debug')).items() if v['port']!=25566][0]+'/files/write?file=/plugins/Essentials/config.yml',data=b'nick: 1',headers={'Authorization':'Bearer '+key,'Content-Type':'text/plain','Accept':'application/json'}); op(r); 
    open('EssentialsX-2.21.jar','wb').write(b'PK'*300); sub('Файлы'); row('plugins').locator('.open').click(); W(); up('EssentialsX-2.21.jar'); W(2500); sub('Плагины'); W(800); x.shot('plug'); x.sizes('plug'); E('.card .btn',has_text='НАСТРОЙКИ').click(); W(); print('plugin dir',g.inner_text('.crumbs').split(),E('.frow b').all_inner_texts())
    print('errors',x.logs)
