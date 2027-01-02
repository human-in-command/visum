package wire

import (
	"math"
	"strconv"
	"strings"
)

type rgbColor struct {
	r, g, b uint8
}

var cssNamedColors = map[string]rgbColor{
	"aliceblue": {240, 248, 255}, "antiquewhite": {250, 235, 215}, "aqua": {0, 255, 255},
	"aquamarine": {127, 255, 212}, "azure": {240, 255, 255}, "beige": {245, 245, 220},
	"bisque": {255, 228, 196}, "black": {0, 0, 0}, "blanchedalmond": {255, 235, 205},
	"blue": {0, 0, 255}, "blueviolet": {138, 43, 226}, "brown": {165, 42, 42},
	"burlywood": {222, 184, 135}, "cadetblue": {95, 158, 160}, "chartreuse": {127, 255, 0},
	"chocolate": {210, 105, 30}, "coral": {255, 127, 80}, "cornflowerblue": {100, 149, 237},
	"cornsilk": {255, 248, 220}, "crimson": {220, 20, 60}, "cyan": {0, 255, 255},
	"darkblue": {0, 0, 139}, "darkcyan": {0, 139, 139}, "darkgoldenrod": {184, 134, 11},
	"darkgray": {169, 169, 169}, "darkgreen": {0, 100, 0}, "darkgrey": {169, 169, 169},
	"darkkhaki": {189, 183, 107}, "darkmagenta": {139, 0, 139}, "darkolivegreen": {85, 107, 47},
	"darkorange": {255, 140, 0}, "darkorchid": {153, 50, 204}, "darkred": {139, 0, 0},
	"darksalmon": {233, 150, 122}, "darkseagreen": {143, 188, 143}, "darkslateblue": {72, 61, 139},
	"darkslategray": {47, 79, 79}, "darkslategrey": {47, 79, 79}, "darkturquoise": {0, 206, 209},
	"darkviolet": {148, 0, 211}, "deeppink": {255, 20, 147}, "deepskyblue": {0, 191, 255},
	"dimgray": {105, 105, 105}, "dimgrey": {105, 105, 105}, "dodgerblue": {30, 144, 255},
	"firebrick": {178, 34, 34}, "floralwhite": {255, 250, 240}, "forestgreen": {34, 139, 34},
	"fuchsia": {255, 0, 255}, "gainsboro": {220, 220, 220}, "ghostwhite": {248, 248, 255},
	"gold": {255, 215, 0}, "goldenrod": {218, 165, 32}, "gray": {128, 128, 128},
	"green": {0, 128, 0}, "greenyellow": {173, 255, 47}, "grey": {128, 128, 128},
	"honeydew": {240, 255, 240}, "hotpink": {255, 105, 180}, "indianred": {205, 92, 92},
	"indigo": {75, 0, 130}, "ivory": {255, 255, 240}, "khaki": {240, 230, 140},
	"lavender": {230, 230, 250}, "lavenderblush": {255, 240, 245}, "lawngreen": {124, 252, 0},
	"lemonchiffon": {255, 250, 205}, "lightblue": {173, 216, 230}, "lightcoral": {240, 128, 128},
	"lightcyan": {224, 255, 255}, "lightgoldenrodyellow": {250, 250, 210}, "lightgray": {211, 211, 211},
	"lightgreen": {144, 238, 144}, "lightgrey": {211, 211, 211}, "lightpink": {255, 182, 193},
	"lightsalmon": {255, 160, 122}, "lightseagreen": {32, 178, 170}, "lightskyblue": {135, 206, 250},
	"lightslategray": {119, 136, 153}, "lightslategrey": {119, 136, 153}, "lightsteelblue": {176, 196, 222},
	"lightyellow": {255, 255, 224}, "lime": {0, 255, 0}, "limegreen": {50, 205, 50},
	"linen": {250, 240, 230}, "magenta": {255, 0, 255}, "maroon": {128, 0, 0},
	"mediumaquamarine": {102, 205, 170}, "mediumblue": {0, 0, 205}, "mediumorchid": {186, 85, 211},
	"mediumpurple": {147, 112, 219}, "mediumseagreen": {60, 179, 113}, "mediumslateblue": {123, 104, 238},
	"mediumspringgreen": {0, 250, 154}, "mediumturquoise": {72, 209, 204}, "mediumvioletred": {199, 21, 133},
	"midnightblue": {25, 25, 112}, "mintcream": {245, 255, 250}, "mistyrose": {255, 228, 225},
	"moccasin": {255, 228, 181}, "navajowhite": {255, 222, 173}, "navy": {0, 0, 128},
	"oldlace": {253, 245, 230}, "olive": {128, 128, 0}, "olivedrab": {107, 142, 35},
	"orange": {255, 165, 0}, "orangered": {255, 69, 0}, "orchid": {218, 112, 214},
	"palegoldenrod": {238, 232, 170}, "palegreen": {152, 251, 152}, "paleturquoise": {175, 238, 238},
	"palevioletred": {219, 112, 147}, "papayawhip": {255, 239, 213}, "peachpuff": {255, 218, 185},
	"peru": {205, 133, 63}, "pink": {255, 192, 203}, "plum": {221, 160, 221},
	"powderblue": {176, 224, 230}, "purple": {128, 0, 128}, "rebeccapurple": {102, 51, 153},
	"red": {255, 0, 0}, "rosybrown": {188, 143, 143}, "royalblue": {65, 105, 225},
	"saddlebrown": {139, 69, 19}, "salmon": {250, 128, 114}, "sandybrown": {244, 164, 96},
	"seagreen": {46, 139, 87}, "seashell": {255, 245, 238}, "sienna": {160, 82, 45},
	"silver": {192, 192, 192}, "skyblue": {135, 206, 235}, "slateblue": {106, 90, 205},
	"slategray": {112, 128, 144}, "slategrey": {112, 128, 144}, "snow": {255, 250, 250},
	"springgreen": {0, 255, 127}, "steelblue": {70, 130, 180}, "tan": {210, 180, 140},
	"teal": {0, 128, 128}, "thistle": {216, 191, 216}, "tomato": {255, 99, 71},
	"turquoise": {64, 224, 208}, "violet": {238, 130, 238}, "wheat": {245, 222, 179},
	"white": {255, 255, 255}, "whitesmoke": {245, 245, 245}, "yellow": {255, 255, 0},
	"yellowgreen": {154, 205, 50},
}

func parseBGColorAttr(raw string) (rgbColor, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return rgbColor{}, false
	}
	if c, transparent, ok := parseCSSColor(s); ok && !transparent {
		return c, true
	}
	if len(s) == 6 {
		if c, transparent, ok := parseHexColor(strings.ToLower(s)); ok && !transparent {
			return c, true
		}
	}
	return rgbColor{}, false
}

func parseCSSColor(raw string) (rgb rgbColor, transparent, ok bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return rgbColor{}, false, false
	}
	if s == "transparent" {
		return rgbColor{}, true, true
	}
	if strings.HasPrefix(s, "#") {
		return parseHexColor(s[1:])
	}
	if strings.HasPrefix(s, "rgb(") || strings.HasPrefix(s, "rgba(") {
		return parseRGBFunc(s)
	}
	if strings.HasPrefix(s, "hsl(") || strings.HasPrefix(s, "hsla(") {
		return parseHSLFunc(s)
	}
	if c, found := cssNamedColors[s]; found {
		return c, false, true
	}
	return rgbColor{}, false, false
}

func parseHexColor(hex string) (rgbColor, bool, bool) {
	switch len(hex) {
	case 3:
		return parseShortHex(hex, false)
	case 4:
		return parseShortHex(hex, true)
	case 6:
		return parseLongHex(hex, false)
	case 8:
		return parseLongHex(hex, true)
	}
	return rgbColor{}, false, false
}

func parseShortHex(hex string, hasAlpha bool) (rgbColor, bool, bool) {
	r, rok := hexNibble(hex[0])
	g, gok := hexNibble(hex[1])
	b, bok := hexNibble(hex[2])
	if !rok || !gok || !bok {
		return rgbColor{}, false, false
	}
	if !hasAlpha {
		return rgbColor{r * 17, g * 17, b * 17}, false, true
	}
	a, aok := hexNibble(hex[3])
	if !aok {
		return rgbColor{}, false, false
	}
	if a == 0 {
		return rgbColor{}, true, true
	}
	if a == 15 {
		return rgbColor{r * 17, g * 17, b * 17}, false, true
	}
	return rgbColor{}, false, false
}

func parseLongHex(hex string, hasAlpha bool) (rgbColor, bool, bool) {
	r, rok := hexByte(hex[0], hex[1])
	g, gok := hexByte(hex[2], hex[3])
	b, bok := hexByte(hex[4], hex[5])
	if !rok || !gok || !bok {
		return rgbColor{}, false, false
	}
	if !hasAlpha {
		return rgbColor{r, g, b}, false, true
	}
	a, aok := hexByte(hex[6], hex[7])
	if !aok {
		return rgbColor{}, false, false
	}
	if a == 0 {
		return rgbColor{}, true, true
	}
	if a == 255 {
		return rgbColor{r, g, b}, false, true
	}
	return rgbColor{}, false, false
}

func hexNibble(c byte) (uint8, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	}
	return 0, false
}

func hexByte(hi, lo byte) (uint8, bool) {
	h, hok := hexNibble(hi)
	l, lok := hexNibble(lo)
	if !hok || !lok {
		return 0, false
	}
	return h*16 + l, true
}

func splitColorArgs(s string) ([]string, bool) {
	open := strings.IndexByte(s, '(')
	if open < 0 || !strings.HasSuffix(s, ")") {
		return nil, false
	}
	inner := strings.TrimSpace(s[open+1 : len(s)-1])
	inner = strings.ReplaceAll(inner, "/", " ")
	inner = strings.ReplaceAll(inner, ",", " ")
	fields := strings.Fields(inner)
	if len(fields) != 3 && len(fields) != 4 {
		return nil, false
	}
	return fields, true
}

func parseRGBFunc(s string) (rgbColor, bool, bool) {
	fields, ok := splitColorArgs(s)
	if !ok {
		return rgbColor{}, false, false
	}
	r, rok := parseRGBChannel(fields[0])
	g, gok := parseRGBChannel(fields[1])
	b, bok := parseRGBChannel(fields[2])
	if !rok || !gok || !bok {
		return rgbColor{}, false, false
	}
	if len(fields) == 4 {
		return applyColorAlpha(rgbColor{r, g, b}, fields[3])
	}
	return rgbColor{r, g, b}, false, true
}

func applyColorAlpha(c rgbColor, rawAlpha string) (rgbColor, bool, bool) {
	alpha, ok := parseAlphaChannel(rawAlpha)
	if !ok {
		return rgbColor{}, false, false
	}
	if alpha <= 0 {
		return rgbColor{}, true, true
	}
	if alpha < 1 {
		return rgbColor{}, false, false
	}
	return c, false, true
}

func parseRGBChannel(s string) (uint8, bool) {
	val, unit, ok := parseCSSLength(s)
	if !ok {
		return 0, false
	}
	if unit == "%" {
		val = val * 255 / 100
	} else if unit != "" {
		return 0, false
	}
	val = math.Round(math.Max(0, math.Min(255, val)))
	return uint8(val), true
}

func parseAlphaChannel(s string) (float64, bool) {
	val, unit, ok := parseCSSLength(s)
	if !ok {
		return 0, false
	}
	if unit == "%" {
		return val / 100, true
	}
	if unit != "" {
		return 0, false
	}
	return val, true
}

func parseHSLFunc(s string) (rgbColor, bool, bool) {
	fields, ok := splitColorArgs(s)
	if !ok {
		return rgbColor{}, false, false
	}
	h, hok := parseHue(fields[0])
	sat, su, sok := parseCSSLength(fields[1])
	lit, lu, lok := parseCSSLength(fields[2])
	if !hok || !sok || !lok || su != "%" || lu != "%" {
		return rgbColor{}, false, false
	}
	c := hslToRGB(h, sat/100, lit/100)
	if len(fields) == 4 {
		return applyColorAlpha(c, fields[3])
	}
	return c, false, true
}

func parseHue(s string) (float64, bool) {
	s = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), "deg")
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	v = math.Mod(v, 360)
	if v < 0 {
		v += 360
	}
	return v, true
}

func hslToRGB(h, s, l float64) rgbColor {
	s = math.Max(0, math.Min(1, s))
	l = math.Max(0, math.Min(1, l))
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := l - c/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g = c, x
	case h < 120:
		r, g = x, c
	case h < 180:
		g, b = c, x
	case h < 240:
		g, b = x, c
	case h < 300:
		r, b = x, c
	default:
		r, b = c, x
	}
	return rgbColor{
		uint8(math.Round((r + m) * 255)),
		uint8(math.Round((g + m) * 255)),
		uint8(math.Round((b + m) * 255)),
	}
}
