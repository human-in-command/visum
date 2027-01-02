package wire

import (
	"strconv"
	"strings"
)

func parseCSSLength(raw string) (float64, string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, "", false
	}
	i := 0
	if s[i] == '+' || s[i] == '-' {
		i++
	}
	digits := 0
	seenDot := false
	for i < len(s) {
		c := s[i]
		if c >= '0' && c <= '9' {
			digits++
			i++
		} else if c == '.' && !seenDot {
			seenDot = true
			i++
		} else {
			break
		}
	}
	if digits == 0 {
		return 0, "", false
	}
	val, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0, "", false
	}
	unit := strings.TrimSpace(s[i:])
	if !validCSSUnit(unit) {
		return 0, "", false
	}
	return val, unit, true
}

func validCSSUnit(unit string) bool {
	switch unit {
	case "", "px", "pt", "em", "rem", "%", "cm", "mm", "in", "pc", "vw", "vh", "ex", "ch", "vmin", "vmax":
		return true
	}
	return false
}

func isCSSZero(raw string) bool {
	val, _, ok := parseCSSLength(raw)
	return ok && val == 0
}

func isTinyDim(raw string) bool {
	val, unit, ok := parseCSSLength(raw)
	if !ok || val < 0 {
		return false
	}
	if val == 0 {
		return true
	}
	return (unit == "px" || unit == "pt") && val <= 1
}

func isCSSZeroOpacity(raw string) bool {
	val, unit, ok := parseCSSLength(raw)
	if !ok || (unit != "" && unit != "%") {
		return false
	}
	return val <= 0
}

func evalFontSize(raw string) (hidden, restores bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "xx-small", "x-small", "small", "medium", "large", "x-large", "xx-large", "xxx-large", "initial":
		return false, true
	}
	val, unit, ok := parseCSSLength(s)
	if !ok || val < 0 {
		return false, false
	}
	if val == 0 {
		return true, false
	}
	if (unit == "px" || unit == "pt") && val <= 1 {
		return true, false
	}
	switch unit {
	case "px", "pt", "rem", "cm", "mm", "in", "pc":
		return false, true
	}
	return false, false
}

func isOffScreenLength(raw string) bool {
	val, unit, ok := parseCSSLength(raw)
	if !ok || val >= 0 {
		return false
	}
	switch unit {
	case "px", "", "vw", "vh", "%":
		return val <= -999
	case "pt":
		return val <= -750
	case "em", "rem":
		return val <= -100
	}
	return false
}

func isHiddenClip(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if !strings.HasPrefix(s, "rect(") || !strings.HasSuffix(s, ")") {
		return false
	}
	inner := strings.ReplaceAll(s[5:len(s)-1], ",", " ")
	fields := strings.Fields(inner)
	if len(fields) != 4 {
		return false
	}
	allZero := true
	for _, f := range fields {
		if !isCSSZero(f) {
			allZero = false
			break
		}
	}
	if allZero {
		return true
	}
	top, tu, tok := parseCSSLength(fields[0])
	right, ru, rok := parseCSSLength(fields[1])
	bottom, bu, bok := parseCSSLength(fields[2])
	left, lu, lok := parseCSSLength(fields[3])
	if tok && bok && tu == bu && top >= bottom {
		return true
	}
	if rok && lok && ru == lu && left >= right {
		return true
	}
	return false
}

func isHiddenClipPath(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if !strings.HasPrefix(s, "inset(") || !strings.HasSuffix(s, ")") {
		return false
	}
	inner := s[6 : len(s)-1]
	if cut := strings.Index(inner, "round"); cut >= 0 {
		inner = inner[:cut]
	}
	fields := strings.Fields(inner)
	if len(fields) < 1 || len(fields) > 4 {
		return false
	}
	pct := make([]float64, len(fields))
	for i, f := range fields {
		v, u, ok := parseCSSLength(f)
		if !ok || u != "%" {
			return false
		}
		pct[i] = v
	}
	t, r, b, l := expandBoxValues(pct)
	return t >= 100 || r >= 100 || b >= 100 || l >= 100 || (t+b) >= 100 || (l+r) >= 100
}

func expandBoxValues(v []float64) (t, r, b, l float64) {
	switch len(v) {
	case 1:
		return v[0], v[0], v[0], v[0]
	case 2:
		return v[0], v[1], v[0], v[1]
	case 3:
		return v[0], v[1], v[2], v[1]
	default:
		return v[0], v[1], v[2], v[3]
	}
}
