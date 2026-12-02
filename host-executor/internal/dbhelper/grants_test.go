package dbhelper

import "testing"

func validSchemaGrant() string {
	return "GRANT " + schoolPrivileges + " ON `educraft_school_alpha`.* TO `ec_alpha`@`%`"
}

func TestValidateSchoolGrantsAllowsBaselineUsageAndExactSchemaGrant(t *testing.T) {
	if err := validateSchoolGrants([]string{"GRANT USAGE ON *.* TO `ec_alpha`@`%`", validSchemaGrant()}, "educraft_school_alpha", "ec_alpha"); err != nil {
		t.Fatal(err)
	}
}
func TestValidateSchoolGrantsRejectsGlobalPrivilegesAndRoles(t *testing.T) {
	cases := [][]string{
		{"GRANT SELECT ON *.* TO `ec_alpha`@`%`", validSchemaGrant()},
		{"GRANT ALL PRIVILEGES ON *.* TO `ec_alpha`@`%`", validSchemaGrant()},
		{"GRANT USAGE ON *.* TO `ec_alpha`@`%` WITH GRANT OPTION", validSchemaGrant()},
		{"GRANT `some_role`@`%` TO `ec_alpha`@`%`", validSchemaGrant()},
	}
	for _, grants := range cases {
		if err := validateSchoolGrants(grants, "educraft_school_alpha", "ec_alpha"); err == nil {
			t.Fatalf("overbroad grants accepted: %v", grants)
		}
	}
}
func TestValidateSchoolGrantsRejectsUnexpectedSchemaAndAccount(t *testing.T) {
	if err := validateSchoolGrants([]string{"GRANT SELECT ON `educraft_school_other`.* TO `ec_alpha`@`%`"}, "educraft_school_alpha", "ec_alpha"); err == nil {
		t.Fatal("other schema accepted")
	}
	if err := validateSchoolGrants([]string{"GRANT " + schoolPrivileges + " ON `educraft_school_alpha`.* TO `ec_other`@`%`"}, "educraft_school_alpha", "ec_alpha"); err == nil {
		t.Fatal("other account accepted")
	}
}
