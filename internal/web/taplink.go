package web

// A tapped phone alert opens the right page. The alert's link is Home
// Assistant's app panel, /app/<slug>/<path>. The panel always loads this page
// at its root, and tells the page in the frame the rest of the path when asked
// (Home Assistant's frontend, src/panels/app/ha-panel-app.ts). The script asks,
// and goes there.

import (
	"net/http"
	"net/url"

	"lifercam/internal/store"
)

// visitPath is the alert's address of a visit (store.VisitPath). It goes on to
// the visit's page.
func (s *Server) visitPath(w http.ResponseWriter, r *http.Request) {
	id, ok := store.VisitID(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	redirect(w, r, "/visit?"+url.Values{"run": {r.PathValue("run")}, "id": {id}}.Encode())
}

// deepLinkTmpl is in the head of every page, and writes something only behind
// the proxy. On a page's first answer it moves only from the root page, and
// once for each path in a browser tab: a page reached by a click is never sent
// back. With no session storage it does not move then, as it could not tell.
// A later answer with another path means Home Assistant itself moved (an alert
// tapped while LiferCam was open), so that one is followed from any page.
const deepLinkTmpl = `{{define "deeplink"}}{{with root}}<script>
(function(){
if(window.parent===window)return;
var root={{.}},seen=null;
function safe(p){return typeof p==="string"&&/^\/(visit|check|heard|list|species|live|summary|settings|sound)(\/[A-Za-z0-9_.-]+)*\/?$/.test(p)&&!/\/\.\.?(\/|$)/.test(p);}
addEventListener("message",function(e){
var d=e.data;
if(e.source!==window.parent||!d||d.type!=="home-assistant/properties")return;
var path=d.route&&typeof d.route.path==="string"?d.route.path:"";
if(seen!==null){
if(path===seen)return;
seen=path;
if(!safe(path))return;
try{sessionStorage.setItem("lifercam.opened:"+path,"1");}catch(err){}
location.replace(root+path);
return;
}
seen=path;
if(location.pathname!==root+"/"||location.search!=="")return;
if(!safe(path))return;
try{
var key="lifercam.opened:"+path;
if(sessionStorage.getItem(key))return;
sessionStorage.setItem(key,"1");
}catch(err){return;}
location.replace(root+path);
});
window.parent.postMessage({type:"home-assistant/subscribe-properties"},"*");
})();
</script>{{end}}{{end}}`
