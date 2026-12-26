from base import *
with P() as p:
    x=T(p); x.g.goto(urls()[0]); x.g.wait_for_timeout(1500); print(x.logs)
