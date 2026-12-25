package instruments

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sagernet/sing/common"
)

var conversionPattern = regexp.MustCompile(`%(?:\{([^}]*)\})?([-+ #0']*)(\d+|\*)?(\.(?:\d*|\*))?(hh|h|ll|l|q|j|z|t|L)?([a-zA-Z@%])`)

var integerBits = map[string]int{"hh": 8, "h": 16, "": 32}

type conversion struct {
	valueType string
	flags     string
	width     string
	precision string
	length    string
	verb      string
}

func conversionsOf(format string) []conversion {
	var conversions []conversion
	for _, match := range conversionPattern.FindAllStringSubmatch(format, -1) {
		if match[6] == "%" {
			continue
		}
		it := conversion{
			flags: strings.ReplaceAll(match[2], "'", ""), width: strings.Trim(match[3], "*"),
			precision: match[4], length: match[5], verb: match[6],
		}
		if it.precision == ".*" {
			it.precision = ""
		}
		for option := range strings.SplitSeq(match[1], ",") {
			if option = strings.TrimSpace(option); option != "" && !slices.Contains([]string{"public", "private", "sensitive"}, option) {
				it.valueType = option
			}
		}
		conversions = append(conversions, it)
	}
	return conversions
}

// A record's message is a list of typed items, narrative text between the
// arguments of the format string. The tap sends every number as 64 bits,
// a UUID as its halves and data as its length and 8-byte chunks, all
// little-endian, and leaves the value of * out (pymobiledevice3 daf5068,
// pymobiledevice3/services/dvt/instruments/activity_trace_tap.py:130-353).
func compose(items []any, format string) string {
	type argument struct {
		kind string
		data any
	}
	var arguments []argument
	values := 0
	for _, item := range items {
		pair, _ := item.([]any)
		if len(pair) < 2 {
			continue
		}
		it := argument{kind: cString(pair[0]), data: pair[1]}
		if it.kind != "narrative-text" {
			values++
		}
		arguments = append(arguments, it)
	}
	conversions := conversionsOf(format)
	if values > len(conversions) {
		conversions = make([]conversion, values)
	}
	var builder strings.Builder
	for _, it := range arguments {
		if it.kind == "narrative-text" {
			builder.WriteString(strings.ReplaceAll(cString(it.data), "%%", "%"))
			continue
		}
		builder.WriteString(conversions[0].print(it.kind, it.data))
		conversions = conversions[1:]
	}
	return strings.TrimRight(builder.String(), " \t\n")
}

func (c conversion) print(kind string, data any) string {
	switch {
	case kind == "private":
		return "<private>"
	case kind == "string":
		return c.printString(cString(data))
	case kind == "uuid":
		if halves := chunksOf(data); len(halves) >= 2 {
			slices.Reverse(halves[0])
			slices.Reverse(halves[1])
			return uuidText(slices.Concat(halves[0], halves[1]))
		}
		return ""
	case kind == "data":
		chunks := chunksOf(data)
		if len(chunks) == 0 {
			return ""
		}
		content := slices.Concat(chunks[1:]...)
		content = content[:min(uint64(len(content)), littleEndian(chunks[0]))]
		if len(content) == 16 && (c.valueType == "uuid" || c.valueType == "uuid_t") {
			return uuidText(content)
		}
		return hex.EncodeToString(content)
	case strings.HasPrefix(kind, "uint64"), strings.Contains(kind, "decimal"), kind == "address", kind == "errno-value":
		return c.printNumber(kind, littleEndian(data))
	}
	return "<" + kind + ">"
}

func (c conversion) printString(text string) string {
	switch {
	case c.valueType == "location:escape_only":
		var quoted bytes.Buffer
		encoder := json.NewEncoder(&quoted)
		encoder.SetEscapeHTML(false)
		_ = encoder.Encode(text)
		return strings.ReplaceAll(strings.TrimSuffix(quoted.String(), "\n"), "/", `\/`)
	case c.verb == "@" && text == "":
		return "(null)"
	case c.verb == "s":
		return fmt.Sprintf("%"+strings.Trim(c.flags, "+ #0")+c.width+c.precision+"s", text)
	}
	return text
}

func (c conversion) printNumber(kind string, value uint64) string {
	isHex := kind == "address" || strings.Contains(kind, "hex")
	isDecimal := strings.Contains(kind, "decimal")
	verbs := "diouxXcp"
	switch {
	case isHex:
		verbs = "xXp"
	case isDecimal:
		verbs = "fFeEgG"
	}
	if c.verb == "" || !strings.Contains(verbs, c.verb) {
		switch {
		case isHex:
			return strconv.FormatUint(value, 16)
		case isDecimal:
			return strconv.FormatFloat(math.Float64frombits(value), 'g', -1, 64)
		}
		return strconv.FormatUint(value, 10)
	}
	if isDecimal {
		return fmt.Sprintf("%"+c.flags+c.width+c.precision+c.verb, math.Float64frombits(value))
	}
	bits, isShort := integerBits[c.length]
	if !isShort || c.verb == "p" {
		bits = 64
	}
	signed := int64(value<<(64-bits)) >> (64 - bits)
	value = value << (64 - bits) >> (64 - bits)
	switch c.valueType {
	case "bool":
		return strconv.FormatBool(value != 0)
	case "BOOL":
		if value != 0 {
			return "YES"
		}
		return "NO"
	case "errno", "darwin.errno":
		number := strconv.FormatInt(signed, 10)
		if signed > 0 && signed < int64(len(errnoMessages)) {
			return "[" + number + ": " + errnoMessages[signed] + "]"
		}
		return "[" + number + ": Unknown error: " + number + "]"
	}
	switch c.verb {
	case "d", "i":
		return fmt.Sprintf("%"+c.flags+c.width+c.precision+"d", signed)
	case "c":
		return fmt.Sprintf("%"+strings.Trim(c.flags, "+ #0")+c.width+"c", rune(byte(value)))
	case "p":
		return "0x" + strconv.FormatUint(value, 16)
	}
	flags := strings.NewReplacer("+", "", " ", "").Replace(c.flags)
	if value == 0 && c.verb != "o" {
		flags = strings.ReplaceAll(flags, "#", "")
	}
	verb := c.verb
	if verb == "u" {
		verb = "d"
	}
	return fmt.Sprintf("%"+flags+c.width+c.precision+verb, value)
}

func chunksOf(data any) [][]byte {
	items, _ := data.([]any)
	return common.Map(items, func(it any) []byte {
		return binary.LittleEndian.AppendUint64(nil, littleEndian(it))
	})
}

func uuidText(data []byte) string {
	text := strings.ToUpper(hex.EncodeToString(data))
	return strings.Join([]string{text[:8], text[8:12], text[12:16], text[16:20], text[20:]}, "-")
}
