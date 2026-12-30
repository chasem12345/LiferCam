package track

// forbidden is the cost given to a detection/track pair that the gate does
// not allow. It is far above any real cost, so the solver only picks such a
// pair when nothing else is left, and the caller then drops it.
const forbidden = 1e6

// assign solves the assignment problem with Munkres' method: it picks at
// most one column for each row so that the total cost is the smallest
// possible. The matrix may be rectangular. The result has one entry per row,
// the chosen column or -1 when that row got none (more rows than columns).
//
// Greedy "cheapest pair first" is not used because it can be wrong when two
// birds swap perches: the cheapest single pair may take the detection another
// track needs more. The tracks here number a handful, so the O(n^3) cost of
// the exact method is nothing next to a frame's time budget.
//
// Ties are broken by row and column order, so equal input always gives equal
// output.
func assign(cost [][]float64) []int {
	rows := len(cost)
	out := make([]int, rows)
	for i := range out {
		out[i] = -1
	}
	if rows == 0 || len(cost[0]) == 0 {
		return out
	}
	cols := len(cost[0])
	if rows <= cols {
		return munkres(cost, rows, cols)
	}
	// The method wants no more rows than columns: solve the transpose and
	// turn the answer around.
	t := make([][]float64, cols)
	for j := range t {
		t[j] = make([]float64, rows)
		for i := 0; i < rows; i++ {
			t[j][i] = cost[i][j]
		}
	}
	colToRow := munkres(t, cols, rows)
	for j, i := range colToRow {
		if i >= 0 {
			out[i] = j
		}
	}
	return out
}

// munkres gives every one of rows rows a column of its own, rows <= cols, at
// the smallest total cost. It is written from the published description of
// the method: J. Munkres, "Algorithms for the assignment and transportation
// problems" (1957), in the form F. Bourgeois and J.-C. Lassalle gave it for
// tables that are not square (1971). In their words: zeros of a reduced
// table are "starred" (chosen) or "primed" (candidates), rows and columns
// are "covered", and the table is changed until the stars fill every row.
//
// Zeros are tested exactly. That is sound for floats here: every zero the
// method relies on is made by subtracting a number from itself, and the
// table is only ever changed by adding or subtracting one number at a cell,
// never both.
func munkres(cost [][]float64, rows, cols int) []int {
	// Step 1: a table of its own, each row less its smallest number.
	table := make([][]float64, rows)
	for r := range table {
		table[r] = make([]float64, cols)
		copy(table[r], cost[r])
		least := table[r][0]
		for _, x := range table[r] {
			if x < least {
				least = x
			}
		}
		for c := range table[r] {
			table[r][c] -= least
		}
	}
	starOfRow := make([]int, rows)  // the column of the row's starred zero, -1 for none
	starOfCol := make([]int, cols)  // the row of the column's starred zero, -1 for none
	primeOfRow := make([]int, rows) // the column of the row's primed zero, -1 for none
	rowCovered := make([]bool, rows)
	colCovered := make([]bool, cols)
	for r := range starOfRow {
		starOfRow[r] = -1
	}
	for c := range starOfCol {
		starOfCol[c] = -1
	}
	// Step 2: star a zero wherever its row and column have no star yet.
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			if table[r][c] == 0 && starOfCol[c] < 0 {
				starOfRow[r], starOfCol[c] = c, r
				break
			}
		}
	}
	for {
		// Step 3: cover the columns that hold a star. When there are as many
		// as rows, the stars are the answer.
		stars := 0
		for c := range colCovered {
			colCovered[c] = starOfCol[c] >= 0
			if colCovered[c] {
				stars++
			}
		}
		if stars == rows {
			return starOfRow
		}
		for r := range rowCovered {
			rowCovered[r], primeOfRow[r] = false, -1
		}
		// Step 4: prime uncovered zeros until one is found in a row with no
		// star. A row that has a star is covered and its star's column
		// uncovered. With no uncovered zero left, step 6 makes one.
		var atRow, atCol int
		for {
			atRow, atCol = uncoveredZero(table, rowCovered, colCovered)
			if atRow < 0 {
				shift(table, rowCovered, colCovered)
				continue
			}
			primeOfRow[atRow] = atCol
			starred := starOfRow[atRow]
			if starred < 0 {
				break
			}
			rowCovered[atRow], colCovered[starred] = true, false
		}
		// Step 5: from that primed zero, go to the star in its column, from
		// there to the prime in the star's row, and so on until a prime
		// whose column has no star. Every prime on the way becomes a star
		// and every star on the way is dropped: one star more than before.
		for r, c := atRow, atCol; ; {
			displaced := starOfCol[c]
			starOfRow[r], starOfCol[c] = c, r
			if displaced < 0 {
				break
			}
			r, c = displaced, primeOfRow[displaced]
		}
	}
}

// uncoveredZero is the first zero, by row and then column, in a row and a
// column that are both uncovered; -1, -1 when there is none.
func uncoveredZero(table [][]float64, rowCovered, colCovered []bool) (int, int) {
	for r, row := range table {
		if rowCovered[r] {
			continue
		}
		for c, x := range row {
			if x == 0 && !colCovered[c] {
				return r, c
			}
		}
	}
	return -1, -1
}

// shift is step 6: the smallest number that no line covers is taken from
// every cell no line covers and added to every cell two lines cover. It makes
// a new uncovered zero and loses none that is starred or primed.
func shift(table [][]float64, rowCovered, colCovered []bool) {
	least, found := 0.0, false
	for r, row := range table {
		if rowCovered[r] {
			continue
		}
		for c, x := range row {
			if !colCovered[c] && (!found || x < least) {
				least, found = x, true
			}
		}
	}
	for r, row := range table {
		for c := range row {
			switch {
			case rowCovered[r] && colCovered[c]:
				row[c] += least
			case !rowCovered[r] && !colCovered[c]:
				row[c] -= least
			}
		}
	}
}
