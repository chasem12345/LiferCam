package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The name box's own list of suggestions, run under Node with a small stand-in
// for the page.
func TestTheNameBoxOffersNamesFromItsOwnList(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is not here to run the script")
	}
	body, _ := namesScript([]string{"American Goldfinch", "Blue Jay", "Carolina Wren", "Northern Cardinal", "Orange-crowned Warbler", "Orange Bullfinch"})
	page := `
function El(tag){this.tagName=tag;this.children=[];this.style={};this.attrs={};this.hidden=false;this.className="";this.l={};this.parentNode=null;this._t=""}
El.prototype.appendChild=function(c){if(c.parentNode){var s=c.parentNode.children;s.splice(s.indexOf(c),1)}c.parentNode=this;this.children.push(c);return c};
El.prototype.insertBefore=function(c,ref){c.parentNode=this;this.children.splice(this.children.indexOf(ref),0,c);return c};
El.prototype.setAttribute=function(k,v){this.attrs[k]=v};El.prototype.removeAttribute=function(k){delete this.attrs[k]};
El.prototype.addEventListener=function(k,f){(this.l[k]=this.l[k]||[]).push(f)};
El.prototype.fire=function(k,e){e=e||{};e.preventDefault=function(){e.stopped=true};(this.l[k]||[]).forEach(function(f){f(e)});return e};
El.prototype.dispatchEvent=function(){};
Object.defineProperty(El.prototype,"textContent",{get:function(){return this._t},set:function(v){this._t=v;if(v==="")this.children=[]}});
var form=new El("div"),inp=new El("input");inp.attrs.list="names";inp.value="";form.appendChild(inp);
var head=new El("head");
global.Event=function(k){this.type=k};
global.getComputedStyle=function(){return {maxWidth:"320px"}};
global.document={head:head,createElement:function(t){return new El(t)},querySelectorAll:function(){return [inp]}};
` + string(body) + `
function fail(m){console.error(m);process.exit(1)}
var w=form.children[0];if(w.className!=="sgw"||w.children[0]!==inp)fail("the box is not wrapped");
if("list" in inp.attrs)fail("the browser's own list is still used");
if(w.style.maxWidth!=="320px")fail("the width was not kept");
var ul=w.children[1];
function shown(){return ul.hidden?"":ul.children.map(function(li){return li.textContent}).join(",")}
inp.value="ora";inp.fire("input");
if(shown()!=="Orange-crowned Warbler,Orange Bullfinch")fail("ora: "+shown());
inp.value="card";inp.fire("input");
if(shown()!=="Northern Cardinal")fail("a word start: "+shown());
inp.value="inch";inp.fire("input");
if(shown()!=="American Goldfinch,Orange Bullfinch")fail("inside a word: "+shown());
inp.value="";inp.fire("input");if(!ul.hidden)fail("open when empty");
inp.value="blue jay";inp.fire("input");if(!ul.hidden)fail("open when the name is already whole");
inp.value="wren";inp.fire("input");
var e=ul.children[0].fire("mousedown");if(!e.stopped)fail("tapping the list takes the focus from the box");
ul.children[0].fire("click");
if(inp.value!=="Carolina Wren"||!ul.hidden)fail("picking: "+inp.value);
inp.value="o";inp.fire("input");inp.fire("keydown",{key:"ArrowDown"});inp.fire("keydown",{key:"ArrowDown"});
var k=inp.fire("keydown",{key:"Enter"});
if(!k.stopped||inp.value!=="Orange Bullfinch")fail("keys: "+inp.value);
`
	file := filepath.Join(t.TempDir(), "suggest.js")
	if err := os.WriteFile(file, []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, file).CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
