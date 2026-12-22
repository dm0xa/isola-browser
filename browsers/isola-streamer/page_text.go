package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	pageTextDefaultLimit = 8000
	pageTextMaxLimit     = 40000
	// pageTextCap bounds what the page may hand back at once, in UTF-16 units.
	pageTextCap        = 2_000_000
	pageTextTimeout    = 10 * time.Second
	pageTextMaxMatches = 20
	pageTextContext    = 150 // characters shown on each side of a match
)

// pageTextScript reads the page as a person would: visible text in reading
// order, with headings, list items and table rows marked. It keeps to the main
// content when the page names one. Text hidden with CSS is left out.
const pageTextScript = `(function(whole, cap){
	var root = document.body, main = false;
	if (!root) return JSON.stringify({url: location.href, title: document.title, text: ''});
	if (!whole) {
		var found = Array.from(document.querySelectorAll('main,[role=main]'));
		if (!found.length) {
			found = Array.from(document.querySelectorAll('article'));
			if (found.length > 1) found = []; // a list of teasers, not one article
		}
		found = found.map(function(el){ return [el, el.innerText.trim().length]; }).sort(function(a, b){ return b[1] - a[1]; })[0];
		if (found && found[1] >= 200) { root = found[0]; main = true; }
	}
	var out = [], size = 0, last = '\n', breaks = 0, marked = false;
	function put(s){
		if (!s || size >= cap || (marked && !s.trim())) return;
		marked = false;
		if (breaks) {
			if (!s.trim()) return;
			s = '\n'.repeat(breaks) + s.replace(/^ /, '');
			breaks = 0;
		}
		out.push(s); size += s.length; last = s[s.length - 1];
	}
	// mark starts a line with a sign that the text itself must follow directly.
	function mark(s){ put(s); marked = true; }
	// line asks for n line breaks before whatever text comes next.
	function line(n){ if (size && !marked) breaks = Math.max(breaks, n); }
	var skip = /^(SCRIPT|STYLE|NOSCRIPT|TEMPLATE|SVG|CANVAS|VIDEO|AUDIO|OBJECT|SELECT|TEXTAREA|HEAD)$/;
	function walk(node, pre, shown){
		if (size >= cap) return;
		if (node.nodeType === 3) {
			if (!shown) return;
			var s = node.data;
			if (!pre) {
				s = s.replace(/\s+/g, ' ');
				if (/\s/.test(last)) s = s.replace(/^ /, '');
			}
			put(s);
			return;
		}
		if (node.nodeType !== 1) return;
		var tag = node.tagName.toUpperCase();
		if (skip.test(tag)) return;
		var view = node.ownerDocument.defaultView, st = view && view.getComputedStyle(node);
		if (!st || st.display === 'none') return;
		if (tag === 'BR') { put('\n'); return; }
		if (tag === 'IFRAME') {
			var doc = null;
			try { doc = node.contentDocument; } catch (e) {}
			if (doc && doc.body) { line(2); walk(doc.body, false, true); line(2); }
			return;
		}
		shown = st.visibility === 'visible';
		pre = /^(pre|break-spaces)/.test(st.whiteSpace);
		var h = /^H([1-6])$/.exec(tag), cell = st.display === 'table-cell';
		var block = !cell && !/^(inline|contents|ruby)/.test(st.display);
		if (h || tag === 'P' || tag === 'PRE' || tag === 'TABLE') line(2); else if (block) line(1);
		// Buttons in a row touch in the markup but not on the screen.
		var apart = st.display === 'inline-block' || tag === 'BUTTON';
		if (apart && !/\s/.test(last)) put(' ');
		if (h) mark('#'.repeat(+h[1]) + ' ');
		else if (tag === 'LI') mark('- ');
		else if (cell && node.previousElementSibling) put(' | ');
		var kids = node.shadowRoot ? node.shadowRoot.childNodes : node.childNodes;
		if (tag === 'SLOT' && node.assignedNodes().length) kids = node.assignedNodes();
		for (var i = 0; i < kids.length; i++) walk(kids[i], pre, shown);
		if (apart && !/\s/.test(last)) put(' ');
		if (h || tag === 'P' || tag === 'PRE' || tag === 'TABLE') line(2); else if (block) line(1);
	}
	walk(root, false, true);
	var text = out.join('').replace(/[ \t]+\n/g, '\n').replace(/\n{3,}/g, '\n\n').trim();
	return JSON.stringify({url: location.href, title: document.title, main: main, text: text, cut: size >= cap});
})(%t, %d)`

type pageText struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	// Main reports that only the page's main content was read.
	Main bool   `json:"main"`
	Text string `json:"text"`
	// Cut reports that the page holds more text than one read may return.
	Cut     bool        `json:"cut,omitempty"`
	Offset  int         `json:"offset"`
	Total   int         `json:"total"`
	Matches []textMatch `json:"matches,omitempty"`
	// MatchCount counts every match, including those beyond Matches.
	MatchCount int `json:"match_count,omitempty"`
}

type textMatch struct {
	Offset int    `json:"offset"`
	Text   string `json:"text"`
}

type pageTextQuery struct {
	whole         bool
	find          string
	offset, limit int
}

func parsePageTextQuery(q url.Values) (pageTextQuery, error) {
	out := pageTextQuery{whole: q.Get("whole") == "1", find: strings.TrimSpace(q.Get("find")), limit: pageTextDefaultLimit}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return out, fmt.Errorf("invalid limit")
		}
		out.limit = min(n, pageTextMaxLimit)
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return out, fmt.Errorf("invalid offset")
		}
		out.offset = n
	}
	return out, nil
}

// slicePageText cuts the requested part, or the passages around find, out of
// the full text. Offsets count characters, never bytes.
func slicePageText(p *pageText, q pageTextQuery) {
	runes := []rune(p.Text)
	p.Total = len(runes)
	if q.find != "" {
		p.Matches, p.MatchCount = findInText(runes, q.find)
		p.Text = ""
		return
	}
	p.Offset = min(q.offset, len(runes))
	p.Text = string(runes[p.Offset:min(p.Offset+q.limit, len(runes))])
}

func findInText(runes []rune, find string) ([]textMatch, int) {
	// Per-rune lower case keeps one rune per rune, so offsets stay valid.
	lower := strings.Map(unicode.ToLower, string(runes))
	needle := strings.Map(unicode.ToLower, find)
	width := utf8.RuneCountInString(needle)
	var out []textMatch
	count, at, shownTo := 0, 0, 0
	for rest := lower; ; {
		i := strings.Index(rest, needle)
		if i < 0 {
			return out, count
		}
		at += utf8.RuneCountInString(rest[:i])
		count++
		// A match the previous passage already shows needs no passage of its own.
		if at+width > shownTo && len(out) < pageTextMaxMatches {
			from := max(at-pageTextContext, 0)
			shownTo = min(at+width+pageTextContext, len(runes))
			out = append(out, textMatch{Offset: at, Text: string(runes[from:shownTo])})
		}
		at += width
		rest = rest[i+len(needle):]
	}
}

// pageTextHandler answers GET /text: the page's readable text, in parts.
func pageTextHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q, err := parsePageTextQuery(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if cdpClient == nil || !cdpClient.Available() {
		http.Error(w, "cdp not available", http.StatusServiceUnavailable)
		return
	}
	raw, err := cdpClient.evaluateStringTimeout(fmt.Sprintf(pageTextScript, q.whole, pageTextCap), pageTextTimeout)
	var page pageText
	if err == nil {
		err = json.Unmarshal([]byte(raw), &page)
	}
	if err != nil {
		log.Printf("page text: %v", err)
		http.Error(w, "reading the page failed", http.StatusInternalServerError)
		return
	}
	slicePageText(&page, q)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(page)
}
