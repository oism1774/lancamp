from base import *
with P() as p:
    x=T(p); x.login(); g=x.g; g.set_viewport_size({'width':1106,'height':753})
    g.click('[data-tab=admin]'); g.wait_for_timeout(1500)
    def watch(n,stop,lim=260):
        seen=[];t0=time.time()
        for i in range(lim):
            q=g.evaluate('()=>[[...document.querySelectorAll(".strip p")].map(e=>e.textContent).join(),[...document.querySelectorAll(".strip .run div")].map(e=>Math.round(e.getBoundingClientRect().width/e.parentNode.getBoundingClientRect().width*100)).join(),[...document.querySelectorAll("#ahead .state,.wrow .state")].map(e=>e.textContent).join(" | "),document.querySelector("#edit .err")?.textContent||""]')
            if not seen or seen[-1][0]!=q[0] or seen[-1][2]!=q[2] or q[3]!=seen[-1][3]: seen.append(q); print(n,round(time.time()-t0,1),q)
            if stop(q): break
            g.wait_for_timeout(200)
    r=g.locator('#edit .wrow',has_text='Сильвия')
    r.locator('.btn').click(); g.wait_for_timeout(1500); x.shot('mv1'); watch('no eula',lambda q:q[3]); x.shot('mvfail')
    K=open('/home/claude/rig/key').read().strip(); import json
    H2={'Authorization':'Bearer '+K,'Accept':'application/json','Content-Type':'text/plain'}
    sv=[s['attributes']['uuid'] for s in json.load(op(U.Request('http://127.0.0.1:8088/api/application/servers',headers=H2)))['data'] if s['attributes']['name']=='Silvia'][0]
    op(U.Request(f'http://127.0.0.1:8088/api/client/servers/{sv}/files/write?file=%2Feula.txt',data=b'eula=true',headers=H2))
    g.locator('#edit .open',has=g.locator('b',has_text='Сильвия')).click(); g.wait_for_timeout(500)
    g.locator('#ahead .btn.go').click(); g.wait_for_timeout(1300); x.shot('mv2'); watch('on',lambda q:'включён' in q[0]); x.shot('mv3'); g.wait_for_timeout(3300); x.shot('mv4')
    g.locator('#edit .btn',has_text='ПЕРЕЗАП').click(); watch('again',lambda q:'снова' in q[0]); g.wait_for_timeout(3500)
    g.locator('#ahead .btn',has_text='ВЫКЛ').click(); watch('off',lambda q:'выключен' in q[0]); g.wait_for_timeout(3500); print(g.inner_text('#ahead')); print(x.logs)
