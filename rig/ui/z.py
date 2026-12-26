from base import *
with P() as p:
    x=T(p); x.login(); g=x.g
    info='()=>({scale,css:[innerWidth/scale|0,innerHeight/scale|0],z:document.getElementById("layer").getBoundingClientRect().width*devicePixelRatio/720,bodyh:document.body.getBoundingClientRect().height,ih:innerHeight})'
    for w,h in S+[(1366,700)]:
        g.set_viewport_size({'width':w,'height':h}); g.wait_for_timeout(250); print(w,h,g.evaluate(info)); g.screenshot(path=f'c-{w}.png')
    g.set_viewport_size({'width':1106,'height':753})
    for tb in ['worlds','mods','admin','profile','settings']:
        g.click(f'[data-tab={tb}]'); g.wait_for_timeout(900); g.screenshot(path=f'z-{tb}.png'); x.sizes(tb)
        g.set_viewport_size({'width':1106,'height':753}); 
    g.locator('#bigger').click(); g.wait_for_timeout(200); print('bigger',g.evaluate(info),g.inner_text('#sizeout')); 
    for i in range(4): g.locator('#bigger').click() if g.locator('#bigger').is_enabled() else print('limit'); g.wait_for_timeout(80)
    g.wait_for_timeout(200); print('max',g.evaluate(info),g.inner_text('#sizeout')); g.screenshot(path='z-max.png'); x.sizes('max')
    print(open(H+'/.local/share/lancamp/settings.json').read()); 
    for i in range(7): g.locator('#smaller').click(); g.wait_for_timeout(60)
    print('small',g.evaluate(info)); x.sizes('small')
    for i in range(2): g.locator('#bigger').click()
    while g.inner_text('#sizeout')!='100%': g.locator('#bigger').click(); g.wait_for_timeout(60)
    g.click('[data-tab=admin]'); g.locator('#edit .wrow .open').nth(1).click(); g.wait_for_timeout(1500); x.sizes('world'); g.set_viewport_size({'width':1280,'height':840}); g.wait_for_timeout(300); g.screenshot(path='z-world.png')
    print('errors',x.logs)
