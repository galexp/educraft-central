package dbhelper

import (
	"fmt"
	"strings"
)

// validateSchoolGrants validates SHOW GRANTS output. MySQL emits a harmless
// baseline `GRANT USAGE ON *.*`; every other global privilege, role grant or
// grant option is rejected. The remaining grant must exactly match the fixed
// schema privilege set for the derived school database and user.
func validateSchoolGrants(grants []string, dbName, user string) error {
	if len(grants) == 0 {
		return fmt.Errorf("no grants returned")
	}
	expected := privilegeSet(schoolPrivileges)
	usageSeen, schemaSeen := false, false
	for _, raw := range grants {
		g := strings.Join(strings.Fields(raw), " ")
		upper := strings.ToUpper(g)
		if strings.HasPrefix(upper, "GRANT USAGE ON *.* TO ") {
			if usageSeen || strings.Contains(upper, "WITH GRANT OPTION") || !accountTargetMatches(g, user) {
				return fmt.Errorf("invalid global usage grant")
			}
			usageSeen = true
			continue
		}
		if !strings.HasPrefix(upper, "GRANT ") || !strings.Contains(upper, " ON ") || strings.Contains(upper, "WITH GRANT OPTION") || strings.Contains(upper, "GRANT OPTION") {
			return fmt.Errorf("unexpected role or grant option")
		}
		on := strings.Index(upper, " ON ")
		to := strings.LastIndex(upper, " TO ")
		if on < 6 || to <= on || !accountTargetMatches(g, user) {
			return fmt.Errorf("malformed grant target")
		}
		target := strings.TrimSpace(g[on+4 : to])
		if target == "*.*" {
			return fmt.Errorf("global privileges are not allowed")
		}
		expectedTarget := quoteIdentifier(dbName) + ".*"
		if target != expectedTarget {
			return fmt.Errorf("unexpected schema target")
		}
		if schemaSeen || !samePrivilegeSet(strings.TrimSpace(g[6:on]), expected) {
			return fmt.Errorf("unexpected school privileges")
		}
		schemaSeen = true
	}
	if !schemaSeen {
		return fmt.Errorf("school schema grant missing")
	}
	return nil
}

func privilegeSet(value string) map[string]bool {
	out := map[string]bool{}
	for _, p := range strings.Split(value, ",") {
		out[strings.ToUpper(strings.TrimSpace(p))] = true
	}
	return out
}
func samePrivilegeSet(value string, expected map[string]bool) bool {
	got := privilegeSet(value)
	if len(got) != len(expected) {
		return false
	}
	for p := range expected {
		if !got[p] {
			return false
		}
	}
	return true
}
func accountTargetMatches(grant, user string) bool {
	i := strings.LastIndex(strings.ToUpper(grant), " TO ")
	if i < 0 {
		return false
	}
	target := strings.TrimSpace(grant[i+4:])
	target = strings.ReplaceAll(target, "`", "")
	target = strings.ReplaceAll(target, "'", "")
	return target == user+"@%"
}
