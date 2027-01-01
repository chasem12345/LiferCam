package web

// The tiles of the Feeder list: each species with its last seven days as a
// small line, and the script that hides the tiles while a name is typed.

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	sparkDays = 7
	sparkW    = 84
	sparkH    = 22
	sparkPad  = 2
)

type sparkline struct {
	Points, Label string
	LastX, LastY  string // today's dot
}

type listTile struct {
	speciesView
	Spark  sparkline
	Find   string // the names, in lower case, for the find box
	Hidden bool   // does not match what was asked for
}

// newSparkline draws visits a day, oldest first, each line on its own scale.
func newSparkline(days [sparkDays]int) sparkline {
	top := 1
	said := make([]string, sparkDays)
	for i, n := range days {
		top = max(top, n)
		said[i] = strconv.Itoa(n)
	}
	points := make([]string, sparkDays)
	var x, y string
	for i, n := range days {
		x = strconv.Itoa(sparkPad + i*(sparkW-2*sparkPad)/(sparkDays-1))
		y = strconv.Itoa(sparkH - sparkPad - n*(sparkH-2*sparkPad)/top)
		points[i] = x + "," + y
	}
	return sparkline{Points: strings.Join(points, " "), LastX: x, LastY: y,
		Label: fmt.Sprintf("Visits a day, last %d days: %s.", sparkDays, strings.Join(said, ", "))}
}

// lastDays counts the visits of the seven days that end today, by species.
type lastDays struct {
	loc  *time.Location
	at   map[string]int // date -> place in the seven
	seen map[string][sparkDays]int
}

func newLastDays(now time.Time, loc *time.Location) *lastDays {
	l := &lastDays{loc: loc, at: map[string]int{}, seen: map[string][sparkDays]int{}}
	y, m, d := now.In(loc).Date()
	for i := range sparkDays {
		// Noon, so that a change of clocks cannot move a day.
		l.at[time.Date(y, m, d-(sparkDays-1-i), 12, 0, 0, 0, loc).Format(time.DateOnly)] = i
	}
	return l
}

func (l *lastDays) add(species string, at time.Time) {
	if i, ok := l.at[at.In(l.loc).Format(time.DateOnly)]; ok {
		days := l.seen[species]
		days[i]++
		l.seen[species] = days
	}
}

// listScript narrows the tiles while a name is typed. Without it the Find
// button does the same.
const listScript = `<script>
(function(){
var box=document.getElementById("find"),none=document.getElementById("nomatch");
if(!box)return;
function find(){
var q=box.value.trim().toLowerCase(),tiles=document.querySelectorAll("[data-find]"),shown=0;
for(var i=0;i<tiles.length;i++){
var no=tiles[i].dataset.find.indexOf(q)<0;
tiles[i].hidden=no;
if(!no&&tiles[i].classList.contains("card"))shown++;
}
if(none)none.hidden=shown>0;
}
box.addEventListener("input",find);
find();
})();
</script>`

const listCSS = `<style>
.spark { display: block; margin: 4px 0; overflow: visible; }
.spark polyline { fill: none; stroke: var(--accent); stroke-width: 1.5; stroke-linejoin: round; }
.spark circle { fill: var(--accent); }
</style>`
