package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDrives_TheReplacementPriceIsReadAndWrittenBack_1889(t *testing.T) {
	const line = "{path: /dev/nvme0, price: 100, replacement_price: 119.99, currency: USD}"
	c := loadYAML(t, "drives:\n  devices: ["+line+"]\n")
	v := &validator{}
	c.resolveDrives(v)
	if err := v.err(); err != nil {
		t.Fatal(err)
	}
	out, err := yaml.Marshal(c.Drives.Devices)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"price: 100\n", "replacement_price: 119.99\n", "currency: USD\n"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("want %q in\n%s", want, out)
		}
	}
}

func TestDrives_AReplacementPriceAloneIsEnoughAndABadOneIsRefusedByName_1889(t *testing.T) {
	if _, err := resolveDrivesDocument(t, "drives: {devices: [{path: /dev/sda, replacement_price: 110, currency: EUR}]}"); err != nil {
		t.Fatalf("a drive nobody remembers the price of can still be replaced: %v", err)
	}
	for want, document := range map[string]string{
		"drives.devices[0].replacement_price: must not be negative": "drives: {devices: [{path: /dev/sda, replacement_price: -1, currency: USD}]}",
		"drives.devices[0].currency: a price needs":                 "drives: {devices: [{path: /dev/sda, replacement_price: 110}]}",
	} {
		_, err := resolveDrivesDocument(t, document)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want a refusal saying %q, got %v", document, want, err)
		}
	}
	_, err := resolveDrivesDocument(t, "drives: {devices: [{path: /dev/sda, price: 90, replacement_price: 110}]}")
	if err == nil || strings.Count(err.Error(), "a price needs") != 1 {
		t.Errorf("two prices without a currency are one problem: %v", err)
	}
}

func TestDrives_AConfigWithOnlyThePricePaidStaysAsItWas_1889(t *testing.T) {
	c := loadYAML(t, "drives:\n  devices: [{path: /dev/sda, price: 100, currency: USD}]\n")
	v := &validator{}
	c.resolveDrives(v)
	if err := v.err(); err != nil {
		t.Fatal(err)
	}
	out, err := yaml.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "price: 100") || strings.Contains(string(out), "replacement_price") {
		t.Fatalf("0.8.1 refuses the new key, so nothing may write it on its own:\n%s", out)
	}
}
