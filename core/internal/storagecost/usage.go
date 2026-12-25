package storagecost

type Usage struct {
	StoredBytes        int64
	Objects            int64
	PutOps             int64
	GetOps             int64
	WrittenBytes       int64
	ReadBytes          int64
	EgressBytes        int64
	MeanOpBytes        int64
	EarlyDeleteBytes   int64
	EarlyDeleteAgeDays int
	RestoreBytes       int64
	RestoreObjects     int64
	RestoreTier        string
	DriveWrittenBytes  int64
	DriveReadBytes     int64
}
