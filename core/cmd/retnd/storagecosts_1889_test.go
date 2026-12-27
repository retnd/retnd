package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func storageCostsText_1889(t *testing.T, device, costs string) string {
	t.Helper()
	configPath, report := drivesDeployment_1881(t)
	leaveOneGoodReading_1881(t, configPath, report)
	text := strings.Replace(readFile(t, configPath), "    - path: /dev/nvme0\n", "    - path: /dev/nvme0\n      rated_tbw: 150\n      currency: USD\n      life_limit_months: 60\n"+device, 1)
	if err := os.WriteFile(configPath, []byte(text+costs), 0o600); err != nil {
		t.Fatal(err)
	}
	var code int
	var stdout string
	stderr := captureStderr(t, func() {
		stdout = captureStdout(t, func() { code = run([]string{"storage-costs", "--config", configPath}) })
	})
	if code != 0 {
		t.Fatalf("storage-costs exited %d\n%s\n%s", code, stdout, stderr)
	}
	start := strings.Index(stdout, "\nOwn Samsung SSD 970 EVO Plus 250GB ")
	if start < 0 {
		t.Fatalf("no column for the drive:\n%s", stdout)
	}
	column, _, _ := strings.Cut(stdout[start+1:], "\n\n")
	return column
}

func requireLines_1889(t *testing.T, column string, patterns ...string) {
	t.Helper()
	for _, p := range patterns {
		if !regexp.MustCompile("(?m)" + p).MatchString(column) {
			t.Errorf("nothing matches %s in\n%s", p, column)
		}
	}
}

func TestStorageCostsPrintsTheReplacementPriceAndBothParts_1889(t *testing.T) {
	column := storageCostsText_1889(t, "      price: 75\n      replacement_price: 150\n      watts: 5\n", "storage_costs:\n  power_price_per_kwh: 0.15\n")
	requireLines_1889(t, column,
		`^  per GB written +0\.001 USD$`,
		`^  per month for this set +\d+\.\d+ USD$`,
		`^    Replacing the drive, spread over its life +\d+\.\d+ USD$`,
		`^    Power +\d+\.\d+ USD$`,
	)
	if strings.Contains(column, "the price paid is used") {
		t.Errorf("the replacement price is entered:\n%s", column)
	}
}

func TestStorageCostsSaysThePricePaidIsUsedAndThatPowerIsMissing_1889(t *testing.T) {
	column := storageCostsText_1889(t, "      price: 75\n      watts: 5\n", "")
	requireLines_1889(t, column,
		`^  note: .*the price paid is used`,
		`^  per GB written +0\.0005 USD$`,
		`^  stored, per GB and month +unknown, at least \d+\.\d+ USD \(.*storage_costs\.power_price_per_kwh`,
		`^  per month for this set +unknown, at least \d+\.\d+ USD \(.*storage_costs\.power_price_per_kwh`,
		`^    Power +unknown \(.*storage_costs\.power_price_per_kwh`,
	)
}
