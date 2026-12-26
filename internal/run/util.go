package run

import "regexp"

func matchString(pat, s string) (bool, error) { return regexp.MatchString(pat, s) }
