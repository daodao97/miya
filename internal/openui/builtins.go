package openui

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func evalBuiltin(name string, args []Value, nowFn func() time.Time) Value {
	arg := func(i int) Value {
		if i < 0 || i >= len(args) {
			return Null()
		}
		return args[i]
	}

	switch name {
	// --- Core List & Math Aggregations ---
	case "Count":
		a := arg(0)
		if a.Kind == KindArray {
			return Number(float64(len(a.Arr)))
		}
		if a.Kind == KindString {
			return Number(float64(len([]rune(a.Str))))
		}
		return Null()

	case "First":
		a := arg(0)
		if a.Kind != KindArray || len(a.Arr) == 0 {
			return Null()
		}
		return a.Arr[0]

	case "Last":
		a := arg(0)
		if a.Kind != KindArray || len(a.Arr) == 0 {
			return Null()
		}
		return a.Arr[len(a.Arr)-1]

	case "Sum":
		nums, ok := numberSlice(arg(0))
		if !ok {
			return Null()
		}
		sum := 0.0
		for _, v := range nums {
			sum += v
		}
		return Number(sum)

	case "Avg":
		nums, ok := numberSlice(arg(0))
		if !ok || len(nums) == 0 {
			return Null()
		}
		sum := 0.0
		for _, v := range nums {
			sum += v
		}
		return Number(sum / float64(len(nums)))

	case "Min":
		if len(args) >= 2 {
			a, aok := arg(0).StrictFloat()
			b, bok := arg(1).StrictFloat()
			if aok && bok {
				return Number(math.Min(a, b))
			}
		}
		nums, ok := numberSlice(arg(0))
		if !ok || len(nums) == 0 {
			return Null()
		}
		m := nums[0]
		for _, v := range nums[1:] {
			if v < m {
				m = v
			}
		}
		return Number(m)

	case "Max":
		if len(args) >= 2 {
			a, aok := arg(0).StrictFloat()
			b, bok := arg(1).StrictFloat()
			if aok && bok {
				return Number(math.Max(a, b))
			}
		}
		nums, ok := numberSlice(arg(0))
		if !ok || len(nums) == 0 {
			return Null()
		}
		m := nums[0]
		for _, v := range nums[1:] {
			if v > m {
				m = v
			}
		}
		return Number(m)

	case "Round":
		dec := 0
		if len(args) >= 2 && !arg(1).IsNull() {
			d, ok := arg(1).AsInt()
			if !ok {
				return Null()
			}
			dec = max(0, min(12, d))
		}
		pow := math.Pow10(dec)
		round1 := func(f float64) float64 {
			return math.Round(f*pow) / pow
		}
		return mapUnaryNumber(arg(0), round1)

	case "Abs":
		return mapUnaryNumber(arg(0), math.Abs)

	case "Floor":
		return mapUnaryNumber(arg(0), math.Floor)

	case "Ceil":
		return mapUnaryNumber(arg(0), math.Ceil)

	case "Sort":
		a := arg(0)
		if a.Kind != KindArray {
			return Null()
		}
		field := arg(1).DisplayString()
		desc := strings.EqualFold(arg(2).DisplayString(), "desc")
		cp := slices.Clone(a.Arr)
		slices.SortStableFunc(cp, func(x, y Value) int {
			vx, vy := fieldOrSelf(x, field), fieldOrSelf(y, field)
			c := compareValues(vx, vy)
			if desc {
				return -c
			}
			return c
		})
		return Array(cp)

	case "Filter":
		a := arg(0)
		if a.Kind != KindArray || len(args) < 4 {
			return Null()
		}
		field := arg(1).DisplayString()
		op := arg(2).DisplayString()
		target := arg(3)
		var out []Value
		for _, item := range a.Arr {
			v := fieldOrSelf(item, field)
			if matchFilterOp(v, op, target) {
				out = append(out, item)
			}
		}
		if out == nil {
			out = []Value{}
		}
		return Array(out)

	// --- Extended List Functions ---
	case "Append":
		a := arg(0)
		if a.Kind != KindArray || len(args) < 2 {
			return Null()
		}
		out := make([]Value, len(a.Arr)+1)
		copy(out, a.Arr)
		out[len(a.Arr)] = arg(1)
		return Array(out)

	case "Prepend":
		a := arg(0)
		if a.Kind != KindArray || len(args) < 2 {
			return Null()
		}
		out := make([]Value, len(a.Arr)+1)
		out[0] = arg(1)
		copy(out[1:], a.Arr)
		return Array(out)

	case "Concat":
		a, b := arg(0), arg(1)
		if a.Kind != KindArray || b.Kind != KindArray {
			return Null()
		}
		out := make([]Value, 0, len(a.Arr)+len(b.Arr))
		out = append(out, a.Arr...)
		out = append(out, b.Arr...)
		return Array(out)

	case "Remove":
		a := arg(0)
		if a.Kind != KindArray || len(args) < 3 {
			return Null()
		}
		field := arg(1).DisplayString()
		target := arg(2)
		out := make([]Value, 0, len(a.Arr))
		for _, item := range a.Arr {
			if !fieldOrSelf(item, field).Equal(target) {
				out = append(out, item)
			}
		}
		return Array(out)

	case "RemoveAt":
		a := arg(0)
		idx, ok := arg(1).AsInt()
		if a.Kind != KindArray || !ok {
			return Null()
		}
		if idx < 0 {
			idx = len(a.Arr) + idx
		}
		if idx < 0 || idx >= len(a.Arr) {
			return Array(slices.Clone(a.Arr))
		}
		out := make([]Value, 0, len(a.Arr)-1)
		out = append(out, a.Arr[:idx]...)
		out = append(out, a.Arr[idx+1:]...)
		return Array(out)

	case "Update":
		a := arg(0)
		if a.Kind != KindArray || len(args) < 5 {
			return Null()
		}
		field := arg(1).DisplayString()
		val := arg(2)
		setField := arg(3).DisplayString()
		setVal := arg(4)
		out := make([]Value, len(a.Arr))
		for i, item := range a.Arr {
			if item.Kind == KindObject && fieldOrSelf(item, field).Equal(val) {
				cp := item.Obj.Clone()
				cp.Set(setField, setVal)
				out[i] = ObjectVal(cp)
			} else {
				out[i] = item
			}
		}
		return Array(out)

	case "Toggle":
		a := arg(0)
		if a.Kind != KindArray || len(args) < 2 {
			return Null()
		}
		target := arg(1)
		found := false
		out := make([]Value, 0, len(a.Arr)+1)
		for _, item := range a.Arr {
			if item.Equal(target) {
				found = true
			} else {
				out = append(out, item)
			}
		}
		if !found {
			out = append(out, target)
		}
		return Array(out)

	case "Includes":
		a := arg(0)
		target := arg(1)
		switch a.Kind {
		case KindArray:
			for _, item := range a.Arr {
				if item.Equal(target) {
					return Bool(true)
				}
			}
			return Bool(false)
		case KindString:
			sub, ok := target.AsString()
			if !ok {
				sub = target.DisplayString()
			}
			return Bool(strings.Contains(a.Str, sub))
		default:
			return Null()
		}

	case "Find":
		a := arg(0)
		if a.Kind != KindArray || len(args) < 3 {
			return Null()
		}
		field := arg(1).DisplayString()
		target := arg(2)
		for _, item := range a.Arr {
			if fieldOrSelf(item, field).Equal(target) {
				return item
			}
		}
		return Null()

	case "IndexOf":
		a := arg(0)
		if a.Kind != KindArray || len(args) < 2 {
			return Null()
		}
		target := arg(1)
		for i, item := range a.Arr {
			if item.Equal(target) {
				return Number(float64(i))
			}
		}
		return Number(-1)

	case "Take":
		a := arg(0)
		n, ok := arg(1).AsInt()
		if a.Kind != KindArray || !ok {
			return Null()
		}
		if n >= 0 {
			end := min(n, len(a.Arr))
			return Array(slices.Clone(a.Arr[:end]))
		}
		start := max(0, len(a.Arr)+n)
		return Array(slices.Clone(a.Arr[start:]))

	case "Slice":
		a := arg(0)
		start, ok := arg(1).AsInt()
		if !ok {
			return Null()
		}
		switch a.Kind {
		case KindArray:
			l := len(a.Arr)
			s, e := resolveSliceBounds(l, start, arg(2))
			return Array(slices.Clone(a.Arr[s:e]))
		case KindString:
			runes := []rune(a.Str)
			s, e := resolveSliceBounds(len(runes), start, arg(2))
			return String(string(runes[s:e]))
		default:
			return Null()
		}

	case "Unique":
		a := arg(0)
		if a.Kind != KindArray {
			return Null()
		}
		var out []Value
		for _, item := range a.Arr {
			dup := false
			for _, seen := range out {
				if seen.Equal(item) {
					dup = true
					break
				}
			}
			if !dup {
				out = append(out, item)
			}
		}
		if out == nil {
			out = []Value{}
		}
		return Array(out)

	case "Reverse":
		a := arg(0)
		if a.Kind != KindArray {
			return Null()
		}
		cp := slices.Clone(a.Arr)
		slices.Reverse(cp)
		return Array(cp)

	case "Range":
		start, ok1 := arg(0).StrictFloat()
		end, ok2 := arg(1).StrictFloat()
		if !ok1 || !ok2 {
			return Null()
		}
		step := 1.0
		if len(args) >= 3 && !arg(2).IsNull() {
			s, ok := arg(2).StrictFloat()
			if !ok || s == 0 {
				return Null()
			}
			step = s
		} else if end < start {
			return Array([]Value{})
		}
		var out []Value
		for cur := start; (step > 0 && cur < end) || (step < 0 && cur > end); cur += step {
			if len(out) >= maxLoopItems {
				break
			}
			out = append(out, Number(cur))
		}
		if out == nil {
			out = []Value{}
		}
		return Array(out)

	case "Pick":
		a := arg(0)
		if a.Kind != KindArray || len(a.Arr) == 0 {
			return Null()
		}
		return a.Arr[rand.IntN(len(a.Arr))]

	case "Shuffle":
		a := arg(0)
		if a.Kind != KindArray {
			return Null()
		}
		cp := slices.Clone(a.Arr)
		rand.Shuffle(len(cp), func(i, j int) { cp[i], cp[j] = cp[j], cp[i] })
		return Array(cp)

	case "Flatten":
		a := arg(0)
		if a.Kind != KindArray {
			return Null()
		}
		var out []Value
		for _, item := range a.Arr {
			if item.Kind == KindArray {
				out = append(out, item.Arr...)
			} else {
				out = append(out, item)
			}
		}
		if out == nil {
			out = []Value{}
		}
		return Array(out)

	case "Chunk":
		a := arg(0)
		sz, ok := arg(1).AsInt()
		if a.Kind != KindArray || !ok || sz <= 0 {
			return Null()
		}
		var out []Value
		for i := 0; i < len(a.Arr); i += sz {
			end := min(len(a.Arr), i+sz)
			out = append(out, Array(slices.Clone(a.Arr[i:end])))
		}
		if out == nil {
			out = []Value{}
		}
		return Array(out)

	// --- Extended Math & Financial / Unit Functions ---
	case "Pow":
		b, ok1 := arg(0).StrictFloat()
		e, ok2 := arg(1).StrictFloat()
		if !ok1 || !ok2 {
			return Null()
		}
		return Number(math.Pow(b, e))

	case "Sqrt":
		x, ok := arg(0).StrictFloat()
		if !ok || x < 0 {
			return Null()
		}
		return Number(math.Sqrt(x))

	case "Random":
		lo, ok1 := arg(0).StrictFloat()
		hi, ok2 := arg(1).StrictFloat()
		if !ok1 || !ok2 || hi < lo {
			return Null()
		}
		if b, _ := arg(2).AsBool(); b {
			iLo, iHi := int64(math.Ceil(lo)), int64(math.Floor(hi))
			if iHi < iLo {
				return Null()
			}
			return Number(float64(iLo + rand.Int64N(iHi-iLo+1)))
		}
		return Number(lo + rand.Float64()*(hi-lo))

	case "Clamp":
		v, ok1 := arg(0).StrictFloat()
		lo, ok2 := arg(1).StrictFloat()
		hi, ok3 := arg(2).StrictFloat()
		if !ok1 || !ok2 || !ok3 {
			return Null()
		}
		if lo > hi {
			lo, hi = hi, lo
		}
		return Number(math.Max(lo, math.Min(hi, v)))

	case "Percent":
		part, ok1 := arg(0).StrictFloat()
		tot, ok2 := arg(1).StrictFloat()
		if !ok1 || !ok2 {
			return Null()
		}
		if tot == 0 {
			return Number(0)
		}
		return Number(part / tot * 100)

	case "Lerp":
		a, ok1 := arg(0).StrictFloat()
		b, ok2 := arg(1).StrictFloat()
		t, ok3 := arg(2).StrictFloat()
		if !ok1 || !ok2 || !ok3 {
			return Null()
		}
		return Number(a + (b-a)*t)

	case "Allocate":
		total, ok := arg(0).StrictFloat()
		weights, wok := numberSlice(arg(1))
		if !ok || !wok || len(weights) == 0 {
			return Null()
		}
		dec := 2
		if len(args) >= 3 && !arg(2).IsNull() {
			d, dok := arg(2).AsInt()
			if !dok {
				return Null()
			}
			dec = max(0, min(8, d))
		}
		wSum := 0.0
		for _, w := range weights {
			if w < 0 {
				return Null()
			}
			wSum += w
		}
		if wSum == 0 {
			return Null()
		}
		scale := math.Pow10(dec)
		totalUnits := int64(math.Round(total * scale))
		type remEntry struct {
			idx int
			rem float64
		}
		units := make([]int64, len(weights))
		rems := make([]remEntry, len(weights))
		var used int64
		for i, w := range weights {
			exact := float64(totalUnits) * (w / wSum)
			fl := math.Floor(exact)
			units[i] = int64(fl)
			used += int64(fl)
			rems[i] = remEntry{idx: i, rem: exact - fl}
		}
		leftover := totalUnits - used
		slices.SortStableFunc(rems, func(a, b remEntry) int {
			if a.rem > b.rem {
				return -1
			}
			if a.rem < b.rem {
				return 1
			}
			return 0
		})
		for i := int64(0); i < leftover && int(i) < len(rems); i++ {
			units[rems[i].idx]++
		}
		out := make([]Value, len(units))
		for i, u := range units {
			out[i] = Number(float64(u) / scale)
		}
		return Array(out)

	case "Payment":
		principal, ok1 := arg(0).StrictFloat()
		rate, ok2 := arg(1).StrictFloat()
		periods, ok3 := arg(2).StrictFloat()
		if !ok1 || !ok2 || !ok3 || periods <= 0 {
			return Null()
		}
		r := rate / 100.0
		if strings.EqualFold(strings.TrimSpace(arg(3).DisplayString()), "decimal") {
			r = rate
		}
		if r <= -1 {
			return Null()
		}
		if r == 0 {
			res := principal / periods
			if math.IsNaN(res) || math.IsInf(res, 0) {
				return Null()
			}
			return Number(res)
		}
		denom := -math.Expm1(-periods * math.Log1p(r))
		if denom == 0 || math.IsNaN(denom) || math.IsInf(denom, 0) {
			return Null()
		}
		res := principal * r / denom
		if math.IsNaN(res) || math.IsInf(res, 0) {
			return Null()
		}
		return Number(res)

	case "Convert":
		val, ok := arg(0).StrictFloat()
		from, ok1 := arg(1).AsString()
		to, ok2 := arg(2).AsString()
		if !ok || !ok1 || !ok2 {
			return Null()
		}
		res, cok := convertUnits(val, strings.ToLower(strings.TrimSpace(from)), strings.ToLower(strings.TrimSpace(to)))
		if !cok {
			return Null()
		}
		return Number(res)

	case "Change":
		cur, ok1 := arg(0).StrictFloat()
		prev, ok2 := arg(1).StrictFloat()
		if !ok1 || !ok2 || prev == 0 {
			return Null()
		}
		return Number((cur - prev) / prev * 100)

	// --- Text & Formatting ---
	case "Format":
		val, ok := arg(0).StrictFloat()
		if !ok {
			return Null()
		}
		kind := "number"
		if s, sok := arg(1).AsString(); sok && s != "" {
			kind = s
		}
		dec := -1
		if len(args) >= 3 && !arg(2).IsNull() {
			if d, dok := arg(2).AsInt(); dok {
				dec = max(0, min(10, d))
			}
		}
		curr := ""
		if s, sok := arg(3).AsString(); sok {
			curr = strings.ToUpper(strings.TrimSpace(s))
		}
		return String(formatNumberKind(val, kind, dec, curr))

	case "Join":
		a := arg(0)
		if a.Kind != KindArray {
			return Null()
		}
		sep := ", "
		if s, ok := arg(1).AsString(); ok {
			sep = s
		}
		field := ""
		if s, ok := arg(2).AsString(); ok {
			field = s
		}
		var parts []string
		for _, item := range a.Arr {
			v := fieldOrSelf(item, field)
			if v.IsNull() {
				continue
			}
			parts = append(parts, v.DisplayString())
		}
		return String(strings.Join(parts, sep))

	case "Plural":
		n, ok := arg(0).StrictFloat()
		word, wok := arg(1).AsString()
		if !ok || !wok {
			return Null()
		}
		plural := word + "s"
		if p, pok := arg(2).AsString(); pok && p != "" {
			plural = p
		}
		if n == 1 {
			return String(FormatPlainNumber(n) + " " + word)
		}
		return String(FormatPlainNumber(n) + " " + plural)

	case "Pad":
		if arg(0).IsNull() {
			return Null()
		}
		s := arg(0).DisplayString()
		length, ok := arg(1).AsInt()
		if !ok {
			return Null()
		}
		padCh := "0"
		if c, cok := arg(2).AsString(); cok && len([]rune(c)) > 0 {
			padCh = string([]rune(c)[0])
		}
		runes := []rune(s)
		if len(runes) >= length {
			return String(s)
		}
		return String(strings.Repeat(padCh, length-len(runes)) + s)

	case "Upper":
		s, ok := arg(0).AsString()
		if !ok {
			return Null()
		}
		return String(strings.ToUpper(s))

	case "Lower":
		s, ok := arg(0).AsString()
		if !ok {
			return Null()
		}
		return String(strings.ToLower(s))

	case "Trim":
		s, ok := arg(0).AsString()
		if !ok {
			return Null()
		}
		return String(strings.TrimSpace(s))

	case "Capitalize":
		s, ok := arg(0).AsString()
		if !ok {
			return Null()
		}
		var sb strings.Builder
		capNext := true
		for _, r := range s {
			if unicode.IsSpace(r) {
				capNext = true
				sb.WriteRune(r)
			} else if capNext {
				sb.WriteRune(unicode.ToUpper(r))
				capNext = false
			} else {
				sb.WriteRune(r)
			}
		}
		return String(sb.String())

	case "Split":
		s, ok := arg(0).AsString()
		if !ok {
			return Null()
		}
		sep := ","
		if sp, sok := arg(1).AsString(); sok {
			sep = sp
		}
		rawParts := strings.Split(s, sep)
		out := make([]Value, 0, len(rawParts))
		for _, p := range rawParts {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, String(p))
			}
		}
		return Array(out)

	case "Replace":
		s, ok1 := arg(0).AsString()
		find, ok2 := arg(1).AsString()
		repl, ok3 := arg(2).AsString()
		if !ok1 || !ok2 || !ok3 {
			return Null()
		}
		return String(strings.ReplaceAll(s, find, repl))

	case "Duration":
		secF, ok := arg(0).StrictFloat()
		if !ok || secF < 0 {
			return Null()
		}
		sec := int64(math.Round(secF))
		style := "short"
		if st, sok := arg(1).AsString(); sok && st != "" {
			style = st
		}
		h := sec / 3600
		m := (sec % 3600) / 60
		s := sec % 60
		if style == "clock" {
			if h > 0 {
				return String(fmt.Sprintf("%d:%02d:%02d", h, m, s))
			}
			return String(fmt.Sprintf("%d:%02d", m, s))
		}
		if h > 0 {
			return String(fmt.Sprintf("%dh %02dm", h, m))
		}
		if m > 0 {
			return String(fmt.Sprintf("%dm %02ds", m, s))
		}
		return String(fmt.Sprintf("%ds", s))

	case "Default":
		v := arg(0)
		fb := arg(1)
		if v.IsNull() || (v.Kind == KindString && v.Str == "") {
			return fb
		}
		return v

	case "MixColor":
		c1, ok1 := parseHexRGB(arg(0).DisplayString())
		c2, ok2 := parseHexRGB(arg(1).DisplayString())
		t, ok3 := arg(2).StrictFloat()
		if !ok1 || !ok2 || !ok3 {
			return Null()
		}
		t = math.Max(0, math.Min(1, t))
		mix := func(a, b uint8) uint8 {
			return uint8(math.Round(float64(a) + (float64(b)-float64(a))*t))
		}
		return String(fmt.Sprintf("#%02x%02x%02x", mix(c1[0], c2[0]), mix(c1[1], c2[1]), mix(c1[2], c2[2])))

	// --- Dates ---
	case "Now":
		return String(nowFn().UTC().Format(time.RFC3339))

	case "Today":
		return String(nowFn().Format("2006-01-02"))

	case "FormatDate":
		tm, hasTime, ok := parseDateValue(arg(0))
		if !ok {
			return Null()
		}
		style := "date"
		if st, sok := arg(1).AsString(); sok && st != "" {
			style = st
		}
		switch style {
		case "date":
			return String(tm.Format("Jan 2, 2006"))
		case "short":
			return String(tm.Format("Jan 2"))
		case "long":
			return String(tm.Format("Monday, January 2, 2006"))
		case "weekday":
			return String(tm.Format("Mon"))
		case "month":
			return String(tm.Format("Jan 2006"))
		case "time":
			if !hasTime {
				return Null()
			}
			return String(tm.Format("3:04 PM"))
		case "datetime":
			if !hasTime {
				return Null()
			}
			return String(tm.Format("Jan 2, 2006, 3:04 PM"))
		case "iso":
			return String(tm.Format("2006-01-02"))
		default:
			return Null()
		}

	case "AddDays":
		tm, _, ok := parseDateValue(arg(0))
		days, dok := arg(1).AsInt()
		if !ok || !dok {
			return Null()
		}
		return String(tm.AddDate(0, 0, days).Format("2006-01-02"))

	case "AddMonths":
		tm, _, ok := parseDateValue(arg(0))
		months, mok := arg(1).AsInt()
		if !ok || !mok {
			return Null()
		}
		y, m, d := tm.Date()
		targetMonth := int(m) + months
		ny := y + (targetMonth-1)/12
		nm := (targetMonth-1)%12 + 1
		if nm <= 0 {
			nm += 12
			ny--
		}
		// Keep within target month (e.g. Jan 31 + 1 -> Feb 28/29)
		lastDay := time.Date(ny, time.Month(nm)+1, 0, 0, 0, 0, 0, tm.Location()).Day()
		if d > lastDay {
			d = lastDay
		}
		return String(time.Date(ny, time.Month(nm), d, 0, 0, 0, 0, tm.Location()).Format("2006-01-02"))

	case "DaysBetween":
		t1, _, ok1 := parseDateValue(arg(0))
		t2, _, ok2 := parseDateValue(arg(1))
		if !ok1 || !ok2 {
			return Null()
		}
		d1 := time.Date(t1.Year(), t1.Month(), t1.Day(), 0, 0, 0, 0, time.UTC)
		d2 := time.Date(t2.Year(), t2.Month(), t2.Day(), 0, 0, 0, 0, time.UTC)
		return Number(math.Round(d2.Sub(d1).Hours() / 24))

	case "MonthsBetween":
		t1, _, ok1 := parseDateValue(arg(0))
		t2, _, ok2 := parseDateValue(arg(1))
		if !ok1 || !ok2 {
			return Null()
		}
		months := (t2.Year()-t1.Year())*12 + int(t2.Month()-t1.Month())
		if months > 0 && t2.Day() < t1.Day() {
			months--
		} else if months < 0 && t2.Day() > t1.Day() {
			months++
		}
		return Number(float64(months))

	case "StartOf":
		tm, _, ok := parseDateValue(arg(0))
		unit, uok := arg(1).AsString()
		if !ok || !uok {
			return Null()
		}
		switch unit {
		case "week":
			wd := int(tm.Weekday())
			if wd == 0 {
				wd = 7 // Sunday -> 7 (Monday is 1)
			}
			return String(tm.AddDate(0, 0, -(wd - 1)).Format("2006-01-02"))
		case "month":
			return String(time.Date(tm.Year(), tm.Month(), 1, 0, 0, 0, 0, tm.Location()).Format("2006-01-02"))
		case "year":
			return String(time.Date(tm.Year(), 1, 1, 0, 0, 0, 0, tm.Location()).Format("2006-01-02"))
		default:
			return Null()
		}

	// --- Data & Dashboard Analytics ---
	case "GroupBy":
		a := arg(0)
		keyField, kok := arg(1).AsString()
		if a.Kind != KindArray || !kok {
			return Null()
		}
		valField, _ := arg(2).AsString()
		agg := "sum"
		if valField == "" {
			agg = "count"
		}
		if ag, aok := arg(3).AsString(); aok && ag != "" {
			agg = ag
		}
		var order []string
		keyVals := make(map[string]Value)
		buckets := make(map[string][]float64)
		counts := make(map[string]int)
		for _, item := range a.Arr {
			if item.Kind != KindObject {
				continue
			}
			kv, ok := item.Obj.Get(keyField)
			if !ok || kv.IsNull() {
				continue
			}
			ks := kv.DisplayString()
			if _, seen := counts[ks]; !seen {
				order = append(order, ks)
				keyVals[ks] = kv
			}
			counts[ks]++
			if valField != "" {
				if fv, fok := item.Obj.Get(valField); fok {
					if f, nf := fv.StrictFloat(); nf {
						buckets[ks] = append(buckets[ks], f)
					}
				}
			}
		}
		out := make([]Value, 0, len(order))
		for _, ks := range order {
			o := NewObject()
			o.Set("key", keyVals[ks])
			o.Set("value", aggregateSlice(buckets[ks], counts[ks], agg))
			out = append(out, ObjectVal(o))
		}
		return Array(out)

	case "Pivot":
		a := arg(0)
		rowKey, rok := arg(1).AsString()
		colKey, cok := arg(2).AsString()
		if a.Kind != KindArray || !rok || !cok {
			return Null()
		}
		valField, _ := arg(3).AsString()
		agg := "sum"
		if valField == "" {
			agg = "count"
		}
		if ag, aok := arg(4).AsString(); aok && ag != "" {
			agg = ag
		}
		var rowOrder, colOrder []string
		rowVals := make(map[string]Value)
		colSeen := make(map[string]bool)
		type cell struct {
			nums  []float64
			count int
		}
		grid := make(map[string]map[string]*cell)
		for _, item := range a.Arr {
			if item.Kind != KindObject {
				continue
			}
			rv, ok1 := item.Obj.Get(rowKey)
			cv, ok2 := item.Obj.Get(colKey)
			if !ok1 || !ok2 || rv.IsNull() || cv.IsNull() {
				continue
			}
			rs, cs := rv.DisplayString(), cv.DisplayString()
			if grid[rs] == nil {
				grid[rs] = make(map[string]*cell)
				rowOrder = append(rowOrder, rs)
				rowVals[rs] = rv
			}
			if !colSeen[cs] {
				colSeen[cs] = true
				colOrder = append(colOrder, cs)
			}
			c := grid[rs][cs]
			if c == nil {
				c = &cell{}
				grid[rs][cs] = c
			}
			c.count++
			if valField != "" {
				if fv, fok := item.Obj.Get(valField); fok {
					if f, nf := fv.StrictFloat(); nf {
						c.nums = append(c.nums, f)
					}
				}
			}
		}
		out := make([]Value, 0, len(rowOrder))
		for _, rs := range rowOrder {
			o := NewObject()
			o.Set("key", rowVals[rs])
			for _, cs := range colOrder {
				if c := grid[rs][cs]; c != nil {
					o.Set(cs, aggregateSlice(c.nums, c.count, agg))
				} else {
					o.Set(cs, Number(0))
				}
			}
			out = append(out, ObjectVal(o))
		}
		return Array(out)

	case "Top":
		a := arg(0)
		field, fok := arg(1).AsString()
		n, nok := arg(2).AsInt()
		if a.Kind != KindArray || !fok || !nok || n <= 0 {
			return Null()
		}
		asc := strings.EqualFold(arg(3).DisplayString(), "asc")
		cp := slices.Clone(a.Arr)
		slices.SortStableFunc(cp, func(x, y Value) int {
			c := compareValues(fieldOrSelf(x, field), fieldOrSelf(y, field))
			if asc {
				return c
			}
			return -c
		})
		return Array(cp[:min(n, len(cp))])

	case "Between":
		a := arg(0)
		field, fok := arg(1).AsString()
		if a.Kind != KindArray || !fok {
			return Null()
		}
		lo, hi := arg(2), arg(3)
		var out []Value
		for _, item := range a.Arr {
			v := fieldOrSelf(item, field)
			if v.IsNull() {
				continue
			}
			if !lo.IsNull() && compareBetween(v, lo) < 0 {
				continue
			}
			if !hi.IsNull() && compareBetween(v, hi) > 0 {
				continue
			}
			out = append(out, item)
		}
		if out == nil {
			out = []Value{}
		}
		return Array(out)

	case "Bucket":
		a := arg(0)
		dateField, dok := arg(1).AsString()
		unit, uok := arg(2).AsString()
		if a.Kind != KindArray || !dok || !uok {
			return Null()
		}
		valField, _ := arg(3).AsString()
		agg := "sum"
		if valField == "" {
			agg = "count"
		}
		if ag, aok := arg(4).AsString(); aok && ag != "" {
			agg = ag
		}
		buckets := make(map[string][]float64)
		counts := make(map[string]int)
		var keys []string
		for _, item := range a.Arr {
			if item.Kind != KindObject {
				continue
			}
			dv, ok := item.Obj.Get(dateField)
			if !ok {
				continue
			}
			tm, _, tok := parseDateValue(dv)
			if !tok {
				continue
			}
			var bk string
			switch unit {
			case "day":
				bk = tm.Format("2006-01-02")
			case "week":
				wd := int(tm.Weekday())
				if wd == 0 {
					wd = 7
				}
				bk = tm.AddDate(0, 0, -(wd - 1)).Format("2006-01-02")
			case "month":
				bk = tm.Format("2006-01")
			default:
				return Null()
			}
			if _, seen := counts[bk]; !seen {
				keys = append(keys, bk)
			}
			counts[bk]++
			if valField != "" {
				if fv, fok := item.Obj.Get(valField); fok {
					if f, nf := fv.StrictFloat(); nf {
						buckets[bk] = append(buckets[bk], f)
					}
				}
			}
		}
		slices.Sort(keys)
		out := make([]Value, 0, len(keys))
		for _, bk := range keys {
			o := NewObject()
			o.Set("key", String(bk))
			o.Set("value", aggregateSlice(buckets[bk], counts[bk], agg))
			out = append(out, ObjectVal(o))
		}
		return Array(out)

	case "Cumulative":
		a := arg(0)
		field, fok := arg(1).AsString()
		if a.Kind != KindArray || !fok {
			return Null()
		}
		run := 0.0
		out := make([]Value, len(a.Arr))
		for i, item := range a.Arr {
			if field == "" {
				f, ok := item.StrictFloat()
				if !ok {
					return Null()
				}
				run += f
				out[i] = Number(run)
			} else if item.Kind == KindObject {
				fv, _ := item.Obj.Get(field)
				if f, ok := fv.StrictFloat(); ok {
					run += f
				}
				cp := item.Obj.Clone()
				cp.Set(field, Number(run))
				out[i] = ObjectVal(cp)
			} else {
				out[i] = item
			}
		}
		return Array(out)

	case "MovingAvg":
		a := arg(0)
		field, fok := arg(1).AsString()
		win, wok := arg(2).AsInt()
		if a.Kind != KindArray || !fok || !wok || win <= 0 {
			return Null()
		}
		var window []float64
		out := make([]Value, len(a.Arr))
		for i, item := range a.Arr {
			if field == "" {
				f, ok := item.StrictFloat()
				if !ok {
					return Null()
				}
				window = append(window, f)
				if len(window) > win {
					window = window[len(window)-win:]
				}
				out[i] = Number(meanOf(window))
			} else if item.Kind == KindObject {
				fv, _ := item.Obj.Get(field)
				if f, ok := fv.StrictFloat(); ok {
					window = append(window, f)
					if len(window) > win {
						window = window[len(window)-win:]
					}
				}
				cp := item.Obj.Clone()
				cp.Set(field, Number(meanOf(window)))
				out[i] = ObjectVal(cp)
			} else {
				out[i] = item
			}
		}
		return Array(out)

	case "Histogram":
		nums, ok := numberSlice(arg(0))
		bins, bok := arg(1).AsInt()
		if !ok || !bok || bins <= 0 || len(nums) == 0 {
			return Null()
		}
		lo, hi := nums[0], nums[0]
		for _, v := range nums[1:] {
			if v < lo {
				lo = v
			}
			if v > hi {
				hi = v
			}
		}
		if len(args) >= 3 && !arg(2).IsNull() {
			if f, fok := arg(2).StrictFloat(); fok {
				lo = f
			}
		}
		if len(args) >= 4 && !arg(3).IsNull() {
			if f, fok := arg(3).StrictFloat(); fok {
				hi = f
			}
		}
		width := (hi - lo) / float64(bins)
		if width <= 0 {
			width = 1
		}
		counts := make([]int, bins)
		for _, v := range nums {
			if v < lo || v > hi {
				continue
			}
			idx := int(math.Floor((v - lo) / width))
			if idx >= bins {
				idx = bins - 1
			}
			if idx >= 0 {
				counts[idx]++
			}
		}
		out := make([]Value, bins)
		for i := 0; i < bins; i++ {
			o := NewObject()
			start := lo + float64(i)*width
			o.Set("key", String(FormatPlainNumber(math.Round(start*100)/100)))
			o.Set("value", Number(float64(counts[i])))
			out[i] = ObjectVal(o)
		}
		return Array(out)

	case "Stats":
		nums, ok := numberSlice(arg(0))
		if !ok {
			return Null()
		}
		o := NewObject()
		if len(nums) == 0 {
			for _, k := range []string{"count", "min", "max", "mean", "median", "stdev"} {
				o.Set(k, Number(0))
			}
			return ObjectVal(o)
		}
		sorted := slices.Clone(nums)
		slices.Sort(sorted)
		mean := meanOf(sorted)
		var sq float64
		for _, v := range sorted {
			d := v - mean
			sq += d * d
		}
		n := len(sorted)
		var median float64
		if n%2 == 1 {
			median = sorted[n/2]
		} else {
			median = (sorted[n/2-1] + sorted[n/2]) / 2
		}
		o.Set("count", Number(float64(n)))
		o.Set("min", Number(sorted[0]))
		o.Set("max", Number(sorted[n-1]))
		o.Set("mean", Number(mean))
		o.Set("median", Number(median))
		o.Set("stdev", Number(math.Sqrt(sq/float64(n))))
		return ObjectVal(o)
	}

	return Null()
}

func numberSlice(v Value) ([]float64, bool) {
	if v.Kind != KindArray {
		return nil, false
	}
	out := make([]float64, 0, len(v.Arr))
	for _, item := range v.Arr {
		if item.IsNull() {
			continue
		}
		f, ok := item.StrictFloat()
		if !ok {
			return nil, false
		}
		out = append(out, f)
	}
	return out, true
}

func mapUnaryNumber(v Value, fn func(float64) float64) Value {
	if f, ok := v.StrictFloat(); ok {
		return Number(fn(f))
	}
	if v.Kind == KindArray {
		out := make([]Value, len(v.Arr))
		for i, item := range v.Arr {
			f, ok := item.StrictFloat()
			if !ok {
				return Null()
			}
			out[i] = Number(fn(f))
		}
		return Array(out)
	}
	return Null()
}

func fieldOrSelf(v Value, field string) Value {
	if field == "" {
		return v
	}
	if v.Kind == KindObject {
		if fv, ok := v.Obj.Get(field); ok {
			return fv
		}
	}
	return Null()
}

func compareValues(a, b Value) int {
	af, aok := a.StrictFloat()
	bf, bok := b.StrictFloat()
	if aok && bok {
		if af < bf {
			return -1
		}
		if af > bf {
			return 1
		}
		return 0
	}
	return strings.Compare(a.DisplayString(), b.DisplayString())
}

func compareBetween(a, b Value) int {
	if af, aok := a.StrictFloat(); aok {
		if bf, bok := b.StrictFloat(); bok {
			if af < bf {
				return -1
			}
			if af > bf {
				return 1
			}
			return 0
		}
	}
	if ta, _, ok1 := parseDateValue(a); ok1 {
		if tb, _, ok2 := parseDateValue(b); ok2 {
			da := ta.Format("2006-01-02")
			db := tb.Format("2006-01-02")
			return strings.Compare(da, db)
		}
	}
	return strings.Compare(a.DisplayString(), b.DisplayString())
}

func matchFilterOp(v Value, op string, target Value) bool {
	switch op {
	case "==":
		return v.Equal(target)
	case "!=":
		return !v.Equal(target)
	case "contains":
		if v.Kind == KindArray {
			for _, item := range v.Arr {
				if item.Equal(target) {
					return true
				}
			}
			return false
		}
		return strings.Contains(strings.ToLower(v.DisplayString()), strings.ToLower(target.DisplayString()))
	case "<", "<=", ">", ">=":
		vf, vok := v.StrictFloat()
		tf, tok := target.StrictFloat()
		if !vok || !tok {
			return false
		}
		switch op {
		case "<":
			return vf < tf
		case "<=":
			return vf <= tf
		case ">":
			return vf > tf
		case ">=":
			return vf >= tf
		}
	}
	return false
}

func resolveSliceBounds(length, start int, endVal Value) (int, int) {
	if start < 0 {
		start = max(0, length+start)
	} else if start > length {
		start = length
	}
	end := length
	if !endVal.IsNull() {
		if e, ok := endVal.AsInt(); ok {
			if e < 0 {
				end = max(0, length+e)
			} else if e < length {
				end = e
			}
		}
	}
	if end < start {
		end = start
	}
	return start, end
}

func meanOf(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

func aggregateSlice(nums []float64, count int, agg string) Value {
	switch strings.ToLower(agg) {
	case "count":
		return Number(float64(count))
	case "sum":
		s := 0.0
		for _, v := range nums {
			s += v
		}
		return Number(s)
	case "avg":
		if len(nums) == 0 {
			return Null()
		}
		return Number(meanOf(nums))
	case "min":
		if len(nums) == 0 {
			return Null()
		}
		return Number(slices.Min(nums))
	case "max":
		if len(nums) == 0 {
			return Null()
		}
		return Number(slices.Max(nums))
	default:
		return Null()
	}
}

func currencySymbol(code string) string {
	switch code {
	case "", "USD":
		return "$"
	case "EUR":
		return "€"
	case "GBP":
		return "£"
	case "JPY", "CNY", "RMB":
		return "¥"
	default:
		return code + " "
	}
}

func formatGroupedFloat(val float64, decimals int) string {
	neg := val < 0
	val = math.Abs(val)
	var raw string
	if decimals >= 0 {
		raw = strconv.FormatFloat(val, 'f', decimals, 64)
	} else {
		raw = strconv.FormatFloat(math.Round(val*100)/100, 'f', -1, 64)
	}
	intPart, fracPart, hasDot := strings.Cut(raw, ".")
	var sb strings.Builder
	if neg {
		sb.WriteByte('-')
	}
	n := len(intPart)
	for i := 0; i < n; i++ {
		if i > 0 && (n-i)%3 == 0 {
			sb.WriteByte(',')
		}
		sb.WriteByte(intPart[i])
	}
	if hasDot {
		sb.WriteByte('.')
		sb.WriteString(fracPart)
	}
	return sb.String()
}

func formatNumberKind(val float64, kind string, decimals int, currency string) string {
	switch kind {
	case "currency":
		dec := decimals
		if dec < 0 {
			dec = 2
		}
		sym := currencySymbol(currency)
		if val < 0 {
			return "-" + sym + formatGroupedFloat(-val, dec)
		}
		return sym + formatGroupedFloat(val, dec)
	case "percent":
		dec := decimals
		if dec < 0 {
			dec = 0
		}
		return formatGroupedFloat(val, dec) + "%"
	case "compact":
		sym := ""
		if currency != "" {
			sym = currencySymbol(currency)
		}
		abs := math.Abs(val)
		sign := ""
		if val < 0 {
			sign = "-"
		}
		dec := decimals
		if dec < 0 {
			dec = 1
		}
		switch {
		case abs >= 1e9:
			return sign + sym + strings.TrimSuffix(strconv.FormatFloat(abs/1e9, 'f', dec, 64), ".0") + "B"
		case abs >= 1e6:
			return sign + sym + strings.TrimSuffix(strconv.FormatFloat(abs/1e6, 'f', dec, 64), ".0") + "M"
		case abs >= 1e3:
			return sign + sym + strings.TrimSuffix(strconv.FormatFloat(abs/1e3, 'f', dec, 64), ".0") + "K"
		default:
			return sign + sym + formatGroupedFloat(abs, max(0, decimals))
		}
	default:
		return formatGroupedFloat(val, decimals)
	}
}

func parseHexRGB(s string) ([3]uint8, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return [3]uint8{}, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return [3]uint8{}, false
	}
	return [3]uint8{uint8(v >> 16), uint8(v >> 8), uint8(v)}, true
}

func parseDateValue(v Value) (time.Time, bool, bool) {
	if f, ok := v.StrictFloat(); ok {
		ms := int64(f)
		if ms < 1e11 {
			ms *= 1000
		}
		return time.UnixMilli(ms), true, true
	}
	s, ok := v.AsString()
	if !ok {
		return time.Time{}, false, false
	}
	s = strings.TrimSpace(s)
	if len(s) == 10 {
		if t, err := time.Parse("2006-01-02", s); err == nil {
			return t, false, true
		}
	}
	for _, layout := range []string{time.RFC3339, time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true, true
		}
	}
	return time.Time{}, false, false
}

var unitFactors = map[string]struct {
	cat    string
	factor float64
}{
	// Length (base: m)
	"mm": {"len", 0.001}, "cm": {"len", 0.01}, "m": {"len", 1}, "km": {"len", 1000},
	"in": {"len", 0.0254}, "ft": {"len", 0.3048}, "yd": {"len", 0.9144}, "mi": {"len", 1609.344},
	// Mass (base: g)
	"mg": {"mass", 0.001}, "g": {"mass", 1}, "kg": {"mass", 1000},
	"oz": {"mass", 28.349523125}, "lb": {"mass", 453.59237}, "st": {"mass", 6350.29318},
	// Volume (base: ml, US customary)
	"ml": {"vol", 1}, "l": {"vol", 1000},
	"tsp": {"vol", 4.92892159375}, "tbsp": {"vol", 14.78676478125}, "floz": {"vol", 29.5735295625},
	"cup": {"vol", 236.5882365}, "pt": {"vol", 473.176473}, "qt": {"vol", 946.352946}, "gal": {"vol", 3785.411784},
	// Speed (base: m/s)
	"m/s": {"spd", 1}, "km/h": {"spd", 1.0 / 3.6}, "mph": {"spd", 0.44704}, "kn": {"spd", 1852.0 / 3600.0},
	// Area (base: m2)
	"m2": {"area", 1}, "km2": {"area", 1e6}, "ft2": {"area", 0.09290304}, "ha": {"area", 10000}, "acre": {"area", 4046.8564224},
}

func convertUnits(val float64, from, to string) (float64, bool) {
	if from == to {
		return val, true
	}
	// Temperature
	if (from == "c" || from == "f" || from == "k") && (to == "c" || to == "f" || to == "k") {
		var c float64
		switch from {
		case "c":
			c = val
		case "f":
			c = (val - 32) * 5 / 9
		case "k":
			c = val - 273.15
		}
		switch to {
		case "c":
			return c, true
		case "f":
			return c*9/5 + 32, true
		case "k":
			return c + 273.15, true
		}
	}
	u1, ok1 := unitFactors[from]
	u2, ok2 := unitFactors[to]
	if !ok1 || !ok2 || u1.cat != u2.cat {
		return 0, false
	}
	return val * u1.factor / u2.factor, true
}
