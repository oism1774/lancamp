from base import *
import json
with P() as p:
    x=T(p); x.login(); g=x.g
    g.click('[data-tab=mods]'); g.wait_for_selector('#modlist .tog'); x.shot('mods'); x.sizes('mods')
    g.click('[data-sort=shader]'); g.wait_for_timeout(300); x.shot('shaders'); print(g.locator('#modlist h2').all_inner_texts())
    g.click('[data-sort=resourcepack]'); g.wait_for_selector('#modlist .pager'); x.shot('packs'); x.sizes('packs')
    g.locator('#modlist .chip',has_text='Реализм').first.click(); g.wait_for_timeout(500); g.fill('#modlist .find input','fresh'); g.keyboard.press('Enter'); g.wait_for_timeout(600)
    g.locator('#modlist .pager .btn').nth(1).click(); g.wait_for_timeout(700); print(g.inner_text('#modlist .pager span'),[l for l in open('mock.log').read().split('\n') if 'SEARCH' in l][-2:])
    g.locator('#modlist .m .btn.go').first.click(); g.wait_for_selector('#toast:visible'); print(g.inner_text('#toast')); g.locator('#modlist').evaluate('e=>e.scrollTop=0'); x.shot('packs2'); print(json.load(open(H+'/.local/share/lancamp/packs.json'))[0]['file'])
    print('kept the search',g.input_value('#modlist .find input'))
    g.locator('#modlist .btn',has_text='УДАЛИТЬ').click(); g.wait_for_timeout(500); print('packs left',open(H+'/.local/share/lancamp/packs.json').read())
    g.fill('#modlist .find input','nothing'); g.keyboard.press('Enter'); g.wait_for_timeout(500); print(g.locator('#modlist .shelf .shelf').inner_text())
    g.locator('#modlist .open').first.click() if g.locator('#modlist .open').count() else None
    g.click('[data-tab=admin]'); g.click('[data-part=mod]'); g.wait_for_selector('#shop .pager'); g.wait_for_timeout(500); x.shot('ashop'); g.click('#apcount'); g.wait_for_timeout(300); x.shot('amods'); g.click('[data-shelf=shop]'); x.sizes('ashop')
    g.locator('#shop .open').first.click(); g.wait_for_timeout(400); print('opened',urls()[-1])
    g.locator('#shop .btn.go',has_text='ОДОБРИТЬ').first.click(); g.wait_for_timeout(700); print([l for l in open('mock.log').read().split('\n') if 'MODS' in l][-1])
    g.click('[data-part=shader]'); g.wait_for_selector('#shop .pager'); x.shot('ashader'); g.click('[data-part=mod]'); g.wait_for_timeout(200); g.click('[data-part=spaces]'); g.wait_for_timeout(500)
    # каталог скинов
    g.click('[data-tab=profile]'); g.click('#catalog'); g.wait_for_selector('#skinwait:visible'); g.wait_for_timeout(900); print('site',urls()[-1],'check line for a camp account:',g.is_visible('#checkway')); x.shot('skin'); x.sizes('skin')
    shutil.copy('second.png',H+'/Downloads/skin_123.png'); g.wait_for_selector('#save:visible'); x.shot('skin2'); g.click('#save'); g.wait_for_selector('#toast:visible'); g.wait_for_timeout(300); print(g.inner_text('#toast'))
    g.click('#bynick'); print(g.inner_text('#snlabel')); g.fill('#sn','Notch'); g.click('#snfind'); g.wait_for_timeout(600); print('by nick',g.is_visible('#save')); g.click('#drop')
    g.click('[data-tab=settings]'); x.shot('settings'); g.click('#settings [data-lang=en]'); g.wait_for_timeout(400); x.lang='en'
    for tb in ['camp','worlds','mods','admin']: g.click(f'[data-tab={tb}]'); g.wait_for_timeout(700); x.shot('en-'+tb); x.sizes('en-'+tb)
    g.click('[data-tab=admin]'); g.locator('#edit .wrow .open').nth(1).click(); g.wait_for_timeout(1500); x.shot('en-world'); x.sizes('en-world')
    print('errors',x.logs)
