// Package dog is every floor's dog: it naps under busy workers' desks, trots
// after people, sniffs about, lies on the lounge rug, and runs to bark at a worker that needs input.
// It gets round the furniture on the office floor's grid (src/shared/nav.ts), made in TypeScript and
// shared as data (shared.OfficeNav).
package dog

import (
	"encoding/json"
	"math"
	"sync"

	"github.com/kritnambutt/hive-deck/internal/shared"
)

// Pt is a point on the floor: x, z.
type Pt = [2]float64

const cell = 0.5

// sqrt2 is a float64 variable, so sqrt2-1 is worked out in float64 as JavaScript does (a constant
// expression would be exact), and routes tie-break the same way.
var sqrt2 = math.Sqrt2

// Grid is a floor on a half-meter grid, with what's in the way marked: where you can walk, and the
// way round.
type Grid struct {
	minX, maxX, minZ, maxZ float64
	cols, rows             int
	cells                  []bool
	level                  int
}

var (
	gridsOnce sync.Once
	grids     []*Grid
)

// OfficeGrid is the office floor built out wing rows.
func OfficeGrid(wing int) *Grid {
	gridsOnce.Do(func() {
		var raw []struct {
			Bounds     [4]float64 `json:"bounds"`
			Cols, Rows int
			Cells      string `json:"cells"`
		}
		if err := json.Unmarshal([]byte(shared.OfficeNav), &raw); err != nil {
			panic(err)
		}
		for l, r := range raw {
			g := &Grid{minX: r.Bounds[0], maxX: r.Bounds[1], minZ: r.Bounds[2], maxZ: r.Bounds[3], cols: r.Cols, rows: r.Rows, cells: make([]bool, len(r.Cells)), level: l}
			for i := range r.Cells {
				g.cells[i] = r.Cells[i] == '1'
			}
			grids = append(grids, g)
		}
	})
	return grids[max(0, min(len(grids)-1, wing))]
}

// on is whether (x, z) is on the floor, at least m in from its walls: the room, and the back office
// built out to its level.
func (g *Grid) on(x, z, m float64) bool {
	room := shared.RoomBox
	if x > room[0]+m && x < room[1]-m && z > room[2]+m && z < room[3]-m {
		return true
	}
	w := shared.WingBox
	return g.level > 0 && x > w[0]+m && x < w[1]-m && z > room[2]-float64(g.level)*w[2]+m && z < room[3]-m
}

func (g *Grid) colOf(x float64) int {
	return max(0, min(g.cols-1, int(math.Floor((x-g.minX)/cell))))
}

func (g *Grid) rowOf(z float64) int {
	return max(0, min(g.rows-1, int(math.Floor((z-g.minZ)/cell))))
}

func (g *Grid) centerOf(i int) Pt {
	return Pt{g.minX + (float64(i%g.cols)+0.5)*cell, g.minZ + (float64(i/g.cols)+0.5)*cell}
}

// at is whether cell i is in the way; outside the grid counts as clear, as a typed array reads it.
func (g *Grid) at(i int) bool { return i >= 0 && i < len(g.cells) && g.cells[i] }

// Walkable is whether (x, z) is clear to stand in.
func (g *Grid) Walkable(x, z float64) bool {
	return g.on(x, z, 0) && !g.cells[g.rowOf(z)*g.cols+g.colOf(x)]
}

func sign(v float64) int {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}

// clearLine is whether it can trot straight from a to b: every cell the line crosses is clear.
func (g *Grid) clearLine(a, b Pt) bool {
	c, r := g.colOf(a[0]), g.rowOf(a[1])
	c1, r1 := g.colOf(b[0]), g.rowOf(b[1])
	dx, dz := b[0]-a[0], b[1]-a[1]
	sc, sr := sign(dx), sign(dz)
	inf := math.Inf(1)
	stepC, stepR, nextC, nextR := inf, inf, inf, inf
	if sc != 0 {
		stepC = cell / math.Abs(dx)
		edge := 0.0
		if sc > 0 {
			edge = 1
		}
		nextC = (g.minX + (float64(c)+edge)*cell - a[0]) / dx
	}
	if sr != 0 {
		stepR = cell / math.Abs(dz)
		edge := 0.0
		if sr > 0 {
			edge = 1
		}
		nextR = (g.minZ + (float64(r)+edge)*cell - a[1]) / dz
	}
	for n := 0; n <= g.cols+g.rows; n++ {
		if g.at(r*g.cols + c) {
			return false
		}
		if c == c1 && r == r1 {
			return true
		}
		switch {
		case math.Abs(nextC-nextR) < 1e-9:
			// Right through a corner: both cells beside it count.
			if g.at(r*g.cols+c+sc) || g.at((r+sr)*g.cols+c) {
				return false
			}
			c += sc
			r += sr
			nextC += stepC
			nextR += stepR
		case nextC < nextR:
			c += sc
			nextC += stepC
		default:
			r += sr
			nextR += stepR
		}
	}
	return false
}

// NearestWalkable is p if it's clear to stand in, else the middle of the nearest cell that is.
func (g *Grid) NearestWalkable(p Pt) (Pt, bool) {
	if g.Walkable(p[0], p[1]) {
		return p, true
	}
	best, bestD := -1, math.Inf(1)
	for i, blocked := range g.cells {
		if blocked {
			continue
		}
		c := g.centerOf(i)
		if d := (c[0]-p[0])*(c[0]-p[0]) + (c[1]-p[1])*(c[1]-p[1]); d < bestD {
			best, bestD = i, d
		}
	}
	if best < 0 {
		return p, true
	}
	return g.centerOf(best), false
}

// Route is A* over the grid, then pulled tight: the corners of a route from from to to, both included.
func (g *Grid) Route(from, to Pt) []Pt {
	goal, _ := g.NearestWalkable(to)
	start, same := g.NearestWalkable(from)
	lead := []Pt{from}
	if !same {
		lead = append(lead, start)
	}
	if g.clearLine(start, goal) {
		return append(lead, goal)
	}
	cols, rows := g.cols, g.rows
	s := g.rowOf(start[1])*cols + g.colOf(start[0])
	gi := g.rowOf(goal[1])*cols + g.colOf(goal[0])
	n := len(g.cells)
	cost := make([]float64, n)
	came := make([]int, n)
	closed := make([]bool, n)
	for i := range cost {
		cost[i], came[i] = math.Inf(1), -1
	}
	gc, gr := gi%cols, gi/cols
	h := func(i int) float64 {
		dx := math.Abs(float64(i%cols - gc))
		dz := math.Abs(float64(i/cols - gr))
		// Round the product before adding, as in JavaScript, even on arm64 with fused multiply-add.
		return math.Max(dx, dz) + float64((sqrt2-1)*math.Min(dx, dz))
	}
	var q heap
	cost[s] = 0
	q.push(s, h(s))
	for len(q.items) > 0 {
		i := q.pop()
		if i == gi {
			break
		}
		if closed[i] {
			continue
		}
		closed[i] = true
		c, r := i%cols, i/cols
		for dz := -1; dz <= 1; dz++ {
			for dx := -1; dx <= 1; dx++ {
				if dx == 0 && dz == 0 {
					continue
				}
				nc, nr := c+dx, r+dz
				if nc < 0 || nr < 0 || nc >= cols || nr >= rows {
					continue
				}
				k := nr*cols + nc
				if g.cells[k] || closed[k] {
					continue
				}
				// No cutting corners past something in the way.
				if dx != 0 && dz != 0 && (g.cells[r*cols+nc] || g.cells[nr*cols+c]) {
					continue
				}
				step := 1.0
				if dx != 0 && dz != 0 {
					step = sqrt2
				}
				next := cost[i] + step
				if next >= cost[k] {
					continue
				}
				cost[k], came[k] = next, i
				q.push(k, next+h(k))
			}
		}
	}
	if came[gi] < 0 {
		return append(lead, goal) // nowhere to go round; shouldn't happen in one room
	}
	var cells []Pt
	for i := came[gi]; i != s && i >= 0; i = came[i] {
		cells = append(cells, g.centerOf(i))
	}
	pts := []Pt{start}
	for i := len(cells) - 1; i >= 0; i-- {
		pts = append(pts, cells[i])
	}
	pts = append(pts, goal)
	// Keep only the corners: from each point, straight on to the farthest one it can see.
	out := lead
	for i := 0; i < len(pts)-1; {
		j := len(pts) - 1
		for j > i+1 && !g.clearLine(pts[i], pts[j]) {
			j--
		}
		out = append(out, pts[j])
		i = j
	}
	return out
}

// heap is the same binary heap as nav.ts's, so routes tie-break the same way.
type heap struct {
	items []int
	keys  []float64
}

func (h *heap) push(item int, key float64) {
	i := len(h.items)
	h.items = append(h.items, item)
	h.keys = append(h.keys, key)
	for i > 0 {
		p := (i - 1) >> 1
		if h.keys[p] <= key {
			break
		}
		h.items[i], h.keys[i] = h.items[p], h.keys[p]
		i = p
	}
	h.items[i], h.keys[i] = item, key
}

func (h *heap) pop() int {
	top := h.items[0]
	last := len(h.items) - 1
	item, key := h.items[last], h.keys[last]
	h.items, h.keys = h.items[:last], h.keys[:last]
	if len(h.items) > 0 {
		i := 0
		for {
			l := 2*i + 1
			if l >= len(h.items) {
				break
			}
			m := l
			if l+1 < len(h.items) && h.keys[l+1] < h.keys[l] {
				m = l + 1
			}
			if h.keys[m] >= key {
				break
			}
			h.items[i], h.keys[i] = h.items[m], h.keys[m]
			i = m
		}
		h.items[i], h.keys[i] = item, key
	}
	return top
}

// pathLength is how far it is along pts, corner to corner.
func pathLength(pts []Pt) float64 {
	n := 0.0
	for i := 1; i < len(pts); i++ {
		n += math.Hypot(pts[i][0]-pts[i-1][0], pts[i][1]-pts[i-1][1])
	}
	return n
}
