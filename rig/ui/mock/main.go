package main
import ("bufio";"encoding/base64";"encoding/binary";"encoding/json";"fmt";"io";"net";"net/http";"os";"strings")
var skin,_=os.ReadFile("/home/claude/rig/ui/camper.png"); var model=""; var elys="a.png";var camp=false;var adm=json.RawMessage(`[{"name":"Старый мир","server":"node1.dev.khandev.xyz","all":false,"players":["moonlever","orinlever","Miner21","Builder42"]}]`)
func mc(addr,body string){l,e:=net.Listen("tcp",addr);if e!=nil{panic(e)};for{c,e:=l.Accept();if e!=nil{continue};go func(){defer c.Close();r:=bufio.NewReader(c)
 n,_:=binary.ReadUvarint(r);io.CopyN(io.Discard,r,int64(n)); n,_=binary.ReadUvarint(r);io.CopyN(io.Discard,r,int64(n))
 p:=append([]byte{0},binary.AppendUvarint(nil,uint64(len(body)))...);p=append(p,body...);c.Write(append(binary.AppendUvarint(nil,uint64(len(p))),p...))
 n,e=binary.ReadUvarint(r);if e==nil{b:=make([]byte,n);io.ReadFull(r,b);c.Write(append([]byte{byte(n)},b...))}}()}}
func main(){
 http.ListenAndServe("127.0.0.1:9097",http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){p:=r.URL.Path;fmt.Println(r.Method,p,r.Header.Get("Authorization"));send:=func(v any){json.NewEncoder(w).Encode(v)}
 switch{
 case p=="/authlib-injector/minecraftservices/minecraft/profile":if r.Header.Get("Authorization")!="Bearer T"{w.WriteHeader(401);return};send(map[string]any{"id":"6aae9e9b000000000000000000000001","name":"moonlever"})
 case p=="/drasl/api/v3/players":l:=[]any{};for i,n:=range []string{"moonlever","Player7","Alex","steve","Builder42","Miner21"}{l=append(l,map[string]any{"name":n,"uuid":fmt.Sprintf("00000000-0000-0000-0000-00000000000%d",i)})};send(l)
 case strings.HasPrefix(p,"/drasl/api/v3/players/"):send(map[string]any{"name":"moonlever","userUuid":"U"})
 case strings.HasPrefix(p,"/drasl/api/v3/users"):send(map[string]any{"isAdmin":true})
 case p=="/link/spaces"||p=="/link/worlds"||p=="/link/admin/camp"||p=="/link/admin/world":q,_:=http.NewRequest(r.Method,"http://127.0.0.1:25590"+strings.TrimPrefix(r.URL.String(),"/link"),r.Body);q.Header=r.Header;x,e:=http.DefaultClient.Do(q);if e!=nil{w.WriteHeader(502);return};defer x.Body.Close();w.WriteHeader(x.StatusCode);io.Copy(w,x.Body)
 case p=="/mr/search":q:=r.URL.Query();fmt.Println("SEARCH",r.URL.RawQuery);o:=0;fmt.Sscan(q.Get("offset"),&o);h:=[]any{};names:=strings.Split("Sodium,Zoomify,Xaero's Minimap,AppleSkin,Mouse Tweaks,Sound Physics Remastered,Fresh Animations,Faithful 32x,Complementary Reimagined,BSL Shaders",",")
  if q.Get("query")=="nothing"{send(map[string]any{"hits":h,"total_hits":0});return}
  for i:=0;i<20;i++{n:=names[i%len(names)];if o+i>=len(names){n+=fmt.Sprintf(" %d",o+i)};h=append(h,map[string]any{"project_id":fmt.Sprintf("AAAA%04d",o+i),"slug":"x","title":n,"author":"jellysquid3","description":"The fastest and most compatible rendering optimization mod for Minecraft. Now available for both NeoForge and Fabric!","icon_url":"http://127.0.0.1:9097/cdn/i.png","downloads":123456789/(i*i*i+1),"display_categories":[]string{"optimization","fabric"}})}
  send(map[string]any{"hits":h,"total_hits":873})
 case p=="/mr/projects":send([]any{map[string]any{"id":"AAAA0000","loaders":[]string{"fabric","paper"},"client_side":"required"},map[string]any{"id":"AAAA0001","loaders":[]string{"fabric","paper"},"client_side":"optional"}})
 case strings.HasSuffix(p,"/version")&&strings.Contains(r.URL.RawQuery,"paper"):l:=[]any{};for i:=0;i<14;i++{g:=[]string{"1.16.5","1.21.11","26.2"};if i==0{g=[]string{"26.4","26.4.1"}};l=append(l,map[string]any{"id":fmt.Sprintf("v%d",i),"version_number":fmt.Sprintf("1.2.%d",14-i),"version_type":[]string{"release","beta"}[i%2],"date_published":fmt.Sprintf("2026-%02d-01T00:00:00Z",12-i%12),"game_versions":g})};send(l)
 case strings.HasPrefix(p,"/mr/project/")&&strings.HasSuffix(p,"/version"):send([]any{map[string]any{"version_number":"1.21-r2","version_type":"release","files":[]any{map[string]any{"hashes":map[string]any{"sha512":strings.Repeat("a",128)},"url":"http://127.0.0.1:9097/cdn/p.zip","filename":"Pack.zip","primary":true,"size":4}}}})
 case strings.HasPrefix(p,"/mr/project/"):send(map[string]any{"slug":"fresh","title":"Fresh Animations","description":"Dynamic mobs.","project_type":"resourcepack","icon_url":"http://127.0.0.1:9097/cdn/i.png"})
 case p=="/cdn/i.png":w.Header().Set("Content-Type","image/png");http.ServeFile(w,r,"/home/claude/rig/ui/camper.png")
 case p=="/link/mods":send(modans())
 case p=="/link/admin/mods"&&r.Method=="GET":send(map[string]any{"hits":[]any{map[string]any{"id":"zoom","title":"Zoomify","about":"A zoom mod with infinite customizability."},map[string]any{"id":"sodium","title":"Sodium","about":"The fastest and most compatible rendering optimization mod for Minecraft."},map[string]any{"id":"bad","title":"Bad Mod","about":"Conflicts."}}})
 case p=="/link/admin/mods":b,_:=io.ReadAll(r.Body);fmt.Println("MODS",string(b));var q struct{Op,ID,Group string;On *bool};json.Unmarshal(b,&q);if q.ID=="bad"{w.WriteHeader(422);send(map[string]string{"error":"Bad Mod and Sodium don't work together."});return}
  if q.Op=="approve"&&q.ID=="zoom"{mlist=append(mlist,map[string]any{"id":"zoom","title":"Zoomify","about":"A zoom mod with infinite customizability.","kind":"mod","group":"handy","on":false,"number":"2.15","files":[]any{}})}
  for _,m:=range mlist{if m["id"]==q.ID&&q.On!=nil{m["on"]=*q.On};if m["id"]==q.ID&&q.Group!=""{m["group"]=q.Group}};send(modans())
 case p=="/link/admin/worlds":if r.Header.Get("Authorization")!="Bearer T"{w.WriteHeader(403);return};if r.Method=="PUT"{b,_:=io.ReadAll(r.Body);fmt.Println("SAVED",string(b));if strings.Contains(string(b),"evil"){w.WriteHeader(422);send(map[string]string{"error":"The address of X doesn't look right. Example: node1.dev.khandev.xyz:25566"});return};var v struct{Worlds json.RawMessage};json.Unmarshal(b,&v);adm=v.Worlds;w.WriteHeader(204);return};send(map[string]any{"worlds":adm,"campers":[]string{"Builder42","moonlever","Miner21","orinlever"}})
 case strings.HasSuffix(p,"/authenticate"):var b map[string]any;json.NewDecoder(r.Body).Decode(&b);if b["password"]!="good"{w.WriteHeader(403);return};send(map[string]any{"accessToken":"T","clientToken":b["clientToken"],"selectedProfile":map[string]any{"id":"6aae9e9b000000000000000000000001","name":"moonlever"}})
 case strings.HasPrefix(p,"/authlib-injector/sessionserver"):t:=map[string]any{};if skin!=nil{t["SKIN"]=map[string]any{"url":"http://127.0.0.1:9097/tex.png","metadata":map[string]any{"model":model}}};v,_:=json.Marshal(map[string]any{"textures":t});send(map[string]any{"properties":[]any{map[string]any{"name":"textures","value":base64.StdEncoding.EncodeToString(v)}}})
 case p=="/tex.png":w.Write(skin)
 case r.Method=="PUT":f,_,e:=r.FormFile("file");if e!=nil{fmt.Println(e);w.WriteHeader(400);return};skin,_=io.ReadAll(f);model=r.FormValue("model");fmt.Println("skin",len(skin),"model",model);w.WriteHeader(204)
 case r.Method=="DELETE":skin=nil;w.WriteHeader(204)
 case p=="/set":camp=r.URL.Query().Get("camp")!="";elys=r.URL.Query().Get("s");if elys=="none"{elys="";skin=nil}
 case p=="/link/redeem":send(map[string]any{"accessToken":"T","clientToken":"C","selectedProfile":map[string]any{"id":"6aae9e9b000000000000000000000001","name":"Campfire_Kid"}})
 case strings.HasSuffix(p,"/users/profiles/minecraft/Taken1"),strings.HasSuffix(p,"/users/profiles/minecraft/Builder42"):if strings.HasPrefix(p,"/mj"){w.WriteHeader(404);return};send(map[string]any{"id":"f1"})
 case p=="/mj/users/profiles/minecraft/Notch":send(map[string]any{"id":"f2"})
 case p=="/authlib-injector/api/users/profiles/minecraft/Old_camper":send(map[string]any{"id":"zz"})
 case p=="/ely/api/users/profiles/minecraft/MyEly":send(map[string]any{"id":"e9"})
 case strings.HasPrefix(p,"/ely/api/"),strings.HasPrefix(p,"/mj/"):w.WriteHeader(204)
 case p=="/ely/pic/a.png":http.ServeFile(w,r,"/home/claude/rig/ui/camper.png")
 case p=="/ely/pic/b.png":http.ServeFile(w,r,"/home/claude/rig/ui/second.png")
 case camp&&strings.HasPrefix(p,"/ely/sessionserver")&&strings.HasSuffix(p,"/6aae9e9b000000000000000000000001"):w.WriteHeader(204)
 case strings.HasPrefix(p,"/mjs/"),strings.HasPrefix(p,"/ely/sessionserver"):f:=elys;if strings.HasSuffix(p,"f1")||strings.HasSuffix(p,"f2"){f="b.png"};v:=`{"textures":[]}`;if f!=""{v=`{"textures":{"SKIN":{"url":"http://127.0.0.1:9097/ely/pic/`+f+`","metadata":{"model":"slim"}}}}`};send(map[string]any{"properties":[]any{map[string]any{"name":"textures","value":base64.StdEncoding.EncodeToString([]byte(v))}}})
 case p=="/link/skin":m:=map[string]string{"a.png":"camper.png","b.png":"second.png"}[elys];skin=nil;if m!=""{skin,_=os.ReadFile("/home/claude/rig/ui/"+m)};model="slim";w.WriteHeader(204)
 case p=="/link/worlds":send(map[string]any{"worlds":[]any{map[string]any{"name":"Старый мир","server":"node1.dev.khandev.xyz"},map[string]any{"name":"Новый мир","server":"node1.dev.khandev.xyz:25566"},map[string]any{"name":"Test","server":"node1.dev.khandev.xyz:25567"}}})
 default:w.WriteHeader(404)}}))}

var mlist=[]map[string]any{{"id":"sodium","title":"Sodium","about":"More FPS.","kind":"mod","group":"speed","on":true,"number":"mc26.4-0.9.4-fabric","files":[]any{}},{"id":"fc","title":"FerriteCore","about":"The game uses less memory.","kind":"mod","group":"speed","on":true,"number":"9.0.0-fabric","files":[]any{}},{"id":"iris","title":"Iris Shaders","about":"Lets you turn on shaders in the video settings.","kind":"mod","group":"look","on":false,"number":"1.12.5+26.4-fabric","files":[]any{}},{"id":"bliss","title":"Example Shaders","about":"Soft light and water.","kind":"shader","group":"look","on":false,"number":"r5","files":[]any{}}}
func modans()any{return map[string]any{"game":"26.4.1","fabric":"0.19.2","mods":mlist}}
