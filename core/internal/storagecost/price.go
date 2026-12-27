package storagecost

import "math/big"

type Tier struct {
	UpToGB *int64   `json:"up_to_gb"`
	PerGB  *big.Rat `json:"price"`
}

type Redundancy struct {
	Scheme             string `json:"scheme"`
	PlacesAtLeast      *bool  `json:"places_at_least"`
	PlacesKind         string `json:"places_kind"`
	DesignedDurability string `json:"designed_durability"`
	Quote              string `json:"quote"`
	SourceURL          string `json:"source_url"`
}

type Price struct {
	ID                 string              `json:"id"`
	Label              string              `json:"label"`
	Provider           string              `json:"provider"`
	Service            string              `json:"service"`
	Class              string              `json:"class"`
	Region             string              `json:"region"`
	Currency           string              `json:"currency"`
	ValidFrom          string              `json:"valid_from,omitempty"`
	ValidUntil         string              `json:"valid_until,omitempty"`
	Storage            []Tier              `json:"storage_per_gb_month"`
	PutPer1000         *big.Rat            `json:"put_per_1000"`
	GetPer1000         *big.Rat            `json:"get_per_1000"`
	IngressPerGB       *big.Rat            `json:"ingress_per_gb"`
	RetrievalPerGB     map[string]*big.Rat `json:"retrieval_per_gb"`
	Egress             []Tier              `json:"egress_per_gb"`
	FreeStorageGB      int64               `json:"free_storage_gb,omitempty"`
	FreeEgressGB       int64               `json:"free_egress_gb,omitempty"`
	FreeEgressXStored  int64               `json:"free_egress_times_stored,omitempty"`
	FreePut            int64               `json:"free_put,omitempty"`
	FreeGet            int64               `json:"free_get,omitempty"`
	MinStorageDays     *int                `json:"min_storage_days"`
	MinObjectKB        *int                `json:"min_object_kb"`
	MonthlyMinimum     *big.Rat            `json:"monthly_minimum"`
	MonthlyMinimumKind string              `json:"monthly_minimum_kind,omitempty"`
	GBDefinition       string              `json:"gb_definition"`
	Copies             *int                `json:"copies"`
	Places             *int                `json:"places"`
	Redundancy         *Redundancy         `json:"redundancy"`
	SourceURL          string              `json:"source_url"`
	CollectedOn        string              `json:"collected_on,omitempty"`
}

type DriveSpec struct {
	ID                        string
	Label                     string
	Kind                      string
	Currency                  string
	Count                     int
	Copies                    int
	LocalCopies               int
	PricePerDrive             *big.Rat
	PriceIsPricePaid          bool
	CapacityBytes             int64
	RatedWriteBytes           *int64
	RatedWorkloadBytesPerYear *int64
	LifeEstimateMonths        *big.Rat
	LimitMonths               *int
	Watts                     *big.Rat
	PowerPricePerKWh          *big.Rat
	PowerPriceUnusable        string
	HostSharePerMonth         *big.Rat
}

type Options struct {
	ReportCurrency string
	Rates          map[string]*big.Rat
}
