package cli

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// console is what the plain-text commands write to: results on out, progress
// and warnings on errOut. Titles, reasons and error messages come from
// trackers and servers, so everything it prints is stripped of terminal
// escape sequences and of any credential a server may have echoed back.
type console struct {
	out, errOut io.Writer
	secrets     *strings.Replacer
	now         func() time.Time
	mu          sync.Mutex // guards errOut, the relay logs from several goroutines
}

// newConsole hides the given secrets, in whatever text they appear. Empty ones
// are ignored.
func newConsole(out, errOut io.Writer, secrets ...string) *console {
	var pairs []string
	for _, s := range secrets {
		if s != "" {
			pairs = append(pairs, s, "[hidden]")
		}
	}
	return &console{out: out, errOut: errOut, secrets: strings.NewReplacer(pairs...), now: time.Now}
}

// clean makes external text safe to print. Line breaks are kept.
func (c *console) clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case unicode.IsControl(r):
			return ' '
		case unicode.Is(unicode.Cf, r): // invisible, may reorder the text around it
			return -1
		}
		return r
	}, c.secrets.Replace(s))
}

// printf writes a result line to stdout.
func (c *console) printf(format string, args ...any) {
	fmt.Fprintln(c.out, c.clean(fmt.Sprintf(format, args...)))
}

// blankLine separates a table from what follows. It does nothing after a table
// without rows, which is not printed.
func (c *console) blankLine(rows int) {
	if rows > 0 {
		fmt.Fprintln(c.out)
	}
}

// logf writes a progress line to stderr, with the time: a run paced to spare
// the trackers can last for hours.
func (c *console) logf(format string, args ...any) {
	line := c.clean(fmt.Sprintf(format, args...))
	c.mu.Lock()
	defer c.mu.Unlock()
	fmt.Fprintf(c.errOut, "%s %s\n", c.now().Format("15:04:05"), line)
}

// warnf writes a warning to stderr.
func (c *console) warnf(format string, args ...any) {
	fmt.Fprintf(c.errOut, "warning: %s\n", c.clean(fmt.Sprintf(format, args...)))
}

// safeError is an error whose text went through console.clean.
type safeError struct {
	text string
	err  error
}

func (e *safeError) Error() string { return e.text }
func (e *safeError) Unwrap() error { return e.err }

// safeError makes err safe to print, which main does for every command.
func (c *console) safeError(err error) error {
	if err == nil {
		return nil
	}
	return &safeError{text: c.clean(err.Error()), err: err}
}

// column is a table column. Cells longer than max characters are cut, 0 means
// no limit.
type column struct {
	title string
	max   int
}

// table prints aligned columns, or nothing when there are no rows. The last
// column is best left unlimited: nothing has to line up after it.
func (c *console) table(cols []column, rows [][]string) {
	if len(rows) == 0 {
		return
	}
	lines := make([][]string, 0, len(rows)+1)
	header := make([]string, len(cols))
	widths := make([]int, len(cols))
	for i, col := range cols {
		header[i] = col.title
		widths[i] = utf8.RuneCountInString(col.title)
	}
	lines = append(lines, header)
	for _, row := range rows {
		cells := make([]string, len(cols))
		for i, cell := range row {
			cells[i] = c.cell(cell, cols[i].max)
			widths[i] = max(widths[i], utf8.RuneCountInString(cells[i]))
		}
		lines = append(lines, cells)
	}

	for _, cells := range lines {
		var b strings.Builder
		for i, cell := range cells {
			// fmt pads by characters, not bytes: accented titles stay aligned.
			fmt.Fprintf(&b, "%-*s  ", widths[i], cell)
		}
		fmt.Fprintln(c.out, strings.TrimRight(b.String(), " "))
	}
}

// cell fits text into a table cell: a single line of at most limit characters.
func (c *console) cell(s string, limit int) string {
	s = strings.Join(strings.Fields(c.clean(s)), " ")
	if limit == 0 || utf8.RuneCountInString(s) <= limit {
		return s
	}
	return strings.TrimRight(string([]rune(s)[:limit-1]), " ") + "…"
}

// count returns "1 book", "2 books", "0 books".
func count(n int, singular, plural string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", n, plural)
}
