//go:build (!darwin && !linux) || ios || android

package quota

import "context"

func readPlan(context.Context, string) string { return "" }
