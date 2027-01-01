package audio

import "strconv"

func formatSeconds(x float64) string { return strconv.FormatFloat(x, 'f', 6, 64) }
