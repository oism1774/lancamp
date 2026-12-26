from base import *
with P() as p:
    x=T(p); x.login(); g=x.g
    g.wait_for_timeout(1500); x.shot('camp'); x.sizes('camp')
    g.click('[data-tab=worlds]'); x.shot('worlds'); x.sizes('worlds')
    g.click('[data-tab=admin]'); g.wait_for_timeout(2500); x.shot('list'); x.sizes('list')
    g.locator('#edit .wrow .open').nth(1).click(); g.wait_for_timeout(2500); x.shot('silvia'); x.sizes('world')
    g.click('#edit .link'); g.wait_for_timeout(500); x.shot('space'); x.sizes('space')
    g.locator('#edit .btn.go',has_text='НОВЫЙ МИР').click(); g.wait_for_timeout(300); x.shot('new'); x.sizes('new')
    g.fill('#edit input','Остров'); g.locator('#edit .pick button',has_text='2 ГБ').click(); print('name kept',g.input_value('#edit input'))
    g.locator('#edit .btn.go').click(); g.wait_for_selector('.todo'); g.wait_for_timeout(1500); x.shot('build')
    for i in range(60):
        g.wait_for_timeout(1000)
        if not g.is_visible('.todo') or g.is_visible('.todo .bad'): break
    g.wait_for_timeout(1500); x.shot('built'); print(open('link.log').read()[-1500:]); print('errors',x.logs)
