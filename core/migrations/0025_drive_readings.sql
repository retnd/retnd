CREATE TABLE drive_readings (
    id                  INTEGER PRIMARY KEY,
    device              TEXT NOT NULL,
    serial              TEXT NOT NULL DEFAULT '',
    model               TEXT NOT NULL DEFAULT '',
    kind                TEXT NOT NULL,
    source              TEXT NOT NULL,
    taken_at            TEXT NOT NULL,
    size_bytes          INTEGER CHECK (size_bytes IS NULL OR size_bytes >= 0),
    power_on_hours      INTEGER CHECK (power_on_hours IS NULL OR power_on_hours >= 0),
    temperature_c       INTEGER,
    health_passed       INTEGER CHECK (health_passed IS NULL OR health_passed IN (0, 1)),
    wear_used_percent   REAL CHECK (wear_used_percent IS NULL OR wear_used_percent >= 0),
    read_bytes          INTEGER CHECK (read_bytes IS NULL OR read_bytes >= 0),
    written_bytes       INTEGER CHECK (written_bytes IS NULL OR written_bytes >= 0),
    read_ops            INTEGER CHECK (read_ops IS NULL OR read_ops >= 0),
    write_ops           INTEGER CHECK (write_ops IS NULL OR write_ops >= 0),
    reallocated_sectors INTEGER CHECK (reallocated_sectors IS NULL OR reallocated_sectors >= 0),
    pending_sectors     INTEGER CHECK (pending_sectors IS NULL OR pending_sectors >= 0),
    media_errors        INTEGER CHECK (media_errors IS NULL OR media_errors >= 0)
);

CREATE INDEX drive_readings_by_device ON drive_readings (device, serial, taken_at);
