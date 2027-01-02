package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"time"
)

// The names offered while typing are served once, as a small script of their
// own that the browser keeps, and not inside every page. The name box is a
// plain text box without it, and any name in the name book can be typed
// whether or not it is offered.

// suggestions are the common names offered, sorted: those of the species
// Suggest gives, or every name when it gives none. It is empty when names
// cannot be typed at all.
func (s *Server) suggestions() []string {
	f, ok := s.Names.(finder)
	if !ok {
		return nil
	}
	if s.Suggest != nil {
		var out []string
		for _, id := range s.Suggest() {
			if n := s.Names.Common(id); n != "" {
				out = append(out, n)
			}
		}
		if len(out) > 0 {
			return sortedNames(out)
		}
	}
	return sortedNames(slices.Clone(f.CommonNames()))
}

// sortedNames keeps the list, and so its address, the same from call to call.
func sortedNames(l []string) []string {
	slices.Sort(l)
	return slices.Compact(l)
}

// namesScript gives every name box (input list="names") a list of suggestions
// drawn by the page itself. The browser's own datalist is not used: phones draw
// it see-through over the page (Android, in Home Assistant's app too). Up to 8
// names are offered, those that start with what was typed, or have a word that
// does, first. json.Marshal escapes everything that could end a string or a
// script.
func namesScript(list []string) (body []byte, version string) {
	raw, err := json.Marshal(list)
	if err != nil { // a list of strings always marshals
		raw = []byte("[]")
	}
	var b bytes.Buffer
	b.WriteString("(function(){var n=")
	b.Write(raw)
	b.WriteString(";\n" + suggestScript + "})();\n")
	sum := sha256.Sum256(b.Bytes())
	return b.Bytes(), hex.EncodeToString(sum[:8])
}

// suggestScript runs with the names in n.
const suggestScript = `var st=document.createElement("style");
st.textContent=".sgw{position:relative;display:block;width:100%}.sgw>input{width:100%;max-width:none}" +
".sgl{position:absolute;left:0;right:0;top:100%;z-index:30;margin:4px 0 0;padding:4px 0;list-style:none;" +
"background:var(--card,#fff);color:var(--text,#111);border:1px solid var(--line,#ccc);border-radius:12px;" +
"box-shadow:0 10px 28px rgba(0,0,0,.45);max-height:50vh;overflow-y:auto}" +
".sgl li{padding:11px 14px;cursor:pointer}.sgl li.on,.sgl li:hover{background:var(--soft,#eee)}";
document.head.appendChild(st);
var L=n.map(function(s){return s.toLowerCase()});
function match(q){q=q.trim().toLowerCase();var a=[],b=[];if(!q)return a;
for(var i=0;i<n.length;i++){var p=L[i].indexOf(q);if(p<0)continue;
if(p===0||L[i].charAt(p-1)===" "||L[i].charAt(p-1)==="-"){a.push(n[i]);if(a.length>=8)break}else if(b.length<8)b.push(n[i])}
return a.concat(b).slice(0,8)}
function attach(inp){
var mw=getComputedStyle(inp).maxWidth;inp.removeAttribute("list");
var w=document.createElement("span");w.className="sgw";if(mw&&mw!=="none")w.style.maxWidth=mw;
inp.parentNode.insertBefore(w,inp);w.appendChild(inp);
var ul=document.createElement("ul");ul.className="sgl";ul.hidden=true;ul.setAttribute("role","listbox");w.appendChild(ul);
var items=[],at=-1;
function close(){ul.hidden=true;at=-1}
function mark(){for(var i=0;i<ul.children.length;i++)ul.children[i].className=i===at?"on":""}
function pick(i){inp.value=items[i];close();inp.dispatchEvent(new Event("change",{bubbles:true}))}
function show(){items=match(inp.value);at=-1;ul.textContent="";
if(!items.length||(items.length===1&&items[0].toLowerCase()===inp.value.trim().toLowerCase())){close();return}
items.forEach(function(s,i){var li=document.createElement("li");li.textContent=s;li.setAttribute("role","option");
li.addEventListener("mousedown",function(e){e.preventDefault()});
li.addEventListener("click",function(){pick(i)});ul.appendChild(li)});
ul.hidden=false}
inp.addEventListener("input",show);
inp.addEventListener("blur",function(){setTimeout(close,200)});
inp.addEventListener("keydown",function(e){if(ul.hidden)return;
if(e.key==="ArrowDown"){at=Math.min(at+1,items.length-1);mark();e.preventDefault()}
else if(e.key==="ArrowUp"){at=Math.max(at-1,0);mark();e.preventDefault()}
else if(e.key==="Enter"&&at>=0){pick(at);e.preventDefault()}
else if(e.key==="Escape"){close()}})}
var ins=document.querySelectorAll('input[list="names"]');for(var i=0;i<ins.length;i++)attach(ins[i]);`

// namesURL is the address a page loads the names from, "" when there is no name
// box. It changes when the names do, so the browser may keep each one for long.
func (s *Server) namesURL() string {
	list := s.suggestions()
	if len(list) == 0 {
		return ""
	}
	_, v := namesScript(list)
	return "/names.js?v=" + v
}

func (s *Server) namesJS(w http.ResponseWriter, r *http.Request) {
	body, v := namesScript(s.suggestions())
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("ETag", `"`+v+`"`)
	if r.URL.Query().Get("v") == v {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache") // an old or bare address: ask again
	}
	http.ServeContent(w, r, "names.js", time.Time{}, bytes.NewReader(body))
}
