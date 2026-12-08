package automation

import (
	"errors"
	"fmt"
	"math/bits"
	"strconv"
	"strings"
	"time"
)

// Cron is a standard five-field cron expression, in local time:
// minute, hour, day of month, month, day of week. Each field is a set of
// allowed values as bits.
type Cron struct {
	minute, hour, dom, month, dow uint64
	// A field written * places no limit; when day of month and day of week
	// are both limited, a day matching either is due, as cron has it.
	domAny, dowAny bool
}

var (
	cronMonthNames = map[string]int{
		"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
		"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
	}
	cronDowNames = map[string]int{
		"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6,
	}
)

func ParseCron(spec string) (Cron, error) {
	f := strings.Fields(spec)
	if len(f) != 5 {
		return Cron{}, errors.New(tr("Expected 5 fields: minute hour day month weekday"))
	}
	limits := [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	names := [5]map[string]int{nil, nil, nil, cronMonthNames, cronDowNames}
	var fields [5]uint64
	for i, field := range f {
		b, err := parseCronField(strings.ToLower(field), limits[i][0], limits[i][1], names[i])
		if err != nil {
			return Cron{}, fmt.Errorf(tr("Field %d %q: %v"), i+1, field, err)
		}
		fields[i] = b
	}
	return Cron{minute: fields[0], hour: fields[1], dom: fields[2], month: fields[3], dow: sundayAsZero(fields[4]),
		domAny: cronAny(f[2]), dowAny: cronAny(f[4])}, nil
}

func cronAny(field string) bool { return field == "*" || field == "?" }

// sundayAsZero folds day 7, another name for Sunday, into day 0.
func sundayAsZero(b uint64) uint64 {
	if b&(1<<7) != 0 {
		b = b&^(1<<7) | 1
	}
	return b
}

func parseCronField(s string, lo, hi int, names map[string]int) (uint64, error) {
	var mask uint64
	for _, part := range strings.Split(s, ",") {
		step := 1
		if base, st, ok := strings.Cut(part, "/"); ok {
			n, err := strconv.Atoi(st)
			if err != nil || n < 1 {
				return 0, errors.New(tr("Invalid step"))
			}
			step, part = n, base
		}
		a, b := lo, hi
		if !cronAny(part) {
			x, y, isRange := strings.Cut(part, "-")
			var err error
			if a, err = cronValue(x, lo, hi, names); err != nil {
				return 0, err
			}
			b = a
			switch {
			case isRange:
				if b, err = cronValue(y, lo, hi, names); err != nil {
					return 0, err
				}
				if b < a {
					return 0, errors.New(tr("Range start exceeds range end"))
				}
			case step > 1:
				b = hi
			}
		}
		for v := a; v <= b; v += step {
			mask |= 1 << uint(v)
		}
	}
	return mask, nil
}

func cronValue(s string, lo, hi int, names map[string]int) (int, error) {
	v, err := strconv.Atoi(s)
	if err != nil {
		n, ok := names[s]
		if !ok {
			return 0, fmt.Errorf(tr("Unrecognized value %q"), s)
		}
		v = n
	}
	if v < lo || v > hi {
		return 0, fmt.Errorf(tr("%d is outside the range %d–%d"), v, lo, hi)
	}
	return v, nil
}

func nextBit(mask uint64, from int) int {
	if from < 0 || from >= 64 {
		return -1
	}
	shifted := mask >> uint(from)
	if shifted == 0 {
		return -1
	}
	return from + bits.TrailingZeros64(shifted)
}

func daysInMonth(year int, month time.Month) int {
	switch month {
	case time.April, time.June, time.September, time.November:
		return 30
	case time.February:
		if (year%4 == 0 && year%100 != 0) || year%400 == 0 {
			return 29
		}
		return 28
	default:
		return 31
	}
}

// Next is the first due minute after after, or zero when none comes within
// five years.
func (s Cron) Next(after time.Time) time.Time {
	if s.minute == 0 || s.hour == 0 || s.month == 0 || s.dom == 0 || s.dow == 0 {
		return time.Time{}
	}
	t := after.Truncate(time.Minute).Add(time.Minute)
	loc := t.Location()
	limit := after.AddDate(5, 0, 0)
	firstHour := bits.TrailingZeros64(s.hour)
	firstMinute := bits.TrailingZeros64(s.minute)
	firstMonth := time.Month(bits.TrailingZeros64(s.month))

	for t.Before(limit) {
		m := int(t.Month())
		if s.month&(1<<uint(m)) == 0 {
			nm := nextBit(s.month, m+1)
			if nm < 0 {
				t = time.Date(t.Year()+1, firstMonth, 1, firstHour, firstMinute, 0, 0, loc)
			} else {
				t = time.Date(t.Year(), time.Month(nm), 1, firstHour, firstMinute, 0, 0, loc)
			}
			continue
		}
		if !s.dayMatches(t) {
			y, mo := t.Year(), t.Month()
			maxDay := daysInMonth(y, mo)
			d := t.Day() + 1
			wd := (int(t.Weekday()) + 1) % 7
			found := -1
			if s.dowAny {
				if nd := nextBit(s.dom, d); nd > 0 && nd <= maxDay {
					found = nd
				}
			} else {
				for day := d; day <= maxDay; day++ {
					domMatch := s.dom&(1<<uint(day)) != 0
					dowMatch := s.dow&(1<<uint(wd)) != 0
					var ok bool
					if s.domAny {
						ok = dowMatch
					} else {
						ok = domMatch || dowMatch
					}
					if ok {
						found = day
						break
					}
					wd++
					if wd == 7 {
						wd = 0
					}
				}
			}
			if found > 0 {
				t = time.Date(y, mo, found, firstHour, firstMinute, 0, 0, loc)
			} else {
				nm := nextBit(s.month, int(mo)+1)
				if nm < 0 {
					t = time.Date(y+1, firstMonth, 1, firstHour, firstMinute, 0, 0, loc)
				} else {
					t = time.Date(y, time.Month(nm), 1, firstHour, firstMinute, 0, 0, loc)
				}
			}
			continue
		}
		h := t.Hour()
		if s.hour&(1<<uint(h)) == 0 {
			nh := nextBit(s.hour, h+1)
			if nh < 0 {
				t = time.Date(t.Year(), t.Month(), t.Day()+1, firstHour, firstMinute, 0, 0, loc)
			} else {
				t = time.Date(t.Year(), t.Month(), t.Day(), nh, firstMinute, 0, 0, loc)
			}
			continue
		}
		minVal := t.Minute()
		if s.minute&(1<<uint(minVal)) == 0 {
			nmin := nextBit(s.minute, minVal+1)
			if nmin < 0 {
				t = time.Date(t.Year(), t.Month(), t.Day(), h+1, firstMinute, 0, 0, loc)
			} else {
				t = t.Add(time.Duration(nmin-minVal) * time.Minute)
			}
			continue
		}
		return t
	}
	return time.Time{}
}

func (s Cron) dayMatches(t time.Time) bool {
	dom := s.dom&(1<<uint(t.Day())) != 0
	dow := s.dow&(1<<uint(t.Weekday())) != 0
	if s.domAny || s.dowAny {
		return dom && dow
	}
	return dom || dow
}

// DescribeCron says a schedule in Chinese, as the list and the cards show
// it; a schedule it has no words for is shown as written.
func DescribeCron(spec string) string {
	f := strings.Fields(spec)
	if _, err := ParseCron(spec); err != nil {
		return spec
	}
	minute, hour, dom, month, dow := f[0], f[1], f[2], f[3], f[4]
	if !cronAny(month) {
		return spec
	}
	if strings.HasPrefix(minute, "*/") && cronAny(hour) && cronAny(dom) && cronAny(dow) {
		return tr("Every ") + minute[2:] + tr(" minutes")
	}
	m, err := strconv.Atoi(minute)
	if err != nil {
		return spec
	}
	if cronAny(hour) && cronAny(dom) && cronAny(dow) {
		if m == 0 {
			return tr("Hourly")
		}
		return fmt.Sprintf(tr("Every hour at minute %d"), m)
	}
	if strings.HasPrefix(hour, "*/") && cronAny(dom) && cronAny(dow) {
		return tr("Every ") + hour[2:] + tr(" hours")
	}
	h, err := strconv.Atoi(hour)
	if err != nil {
		return spec
	}
	at := fmt.Sprintf("%d:%02d", h, m)
	switch {
	case cronAny(dom) && cronAny(dow):
		return tr("Daily at ") + at
	case cronAny(dom):
		if days := describeCronDays(dow); days != "" {
			return days + " " + at
		}
	case cronAny(dow):
		if n, err := strconv.Atoi(dom); err == nil {
			return fmt.Sprintf(tr("Monthly on day %d at %s"), n, at)
		}
	}
	return spec
}

func describeCronDays(dow string) string {
	b, err := parseCronField(strings.ToLower(dow), 0, 7, cronDowNames)
	if err != nil {
		return ""
	}
	switch b = sundayAsZero(b); b {
	case 0b0111110:
		return tr("Weekdays")
	case 0b1000001:
		return tr("Weekends")
	}
	names := []string{tr("Sun"), tr("Mon"), tr("Tue"), tr("Wed"), tr("Thu"), tr("Fri"), tr("Sat")}
	var parts []string
	for d := 1; d <= 7; d++ {
		if i := d % 7; b&(1<<uint(i)) != 0 {
			parts = append(parts, names[i])
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return tr("Weekly: ") + strings.Join(parts, ", ")
}
