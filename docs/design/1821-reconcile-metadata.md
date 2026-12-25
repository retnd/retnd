# Reconcile checks metadata, the scrub reads content (#1821)

I changed who reads local backup content. Until now reconciliation hashed every local copy at the
start of every cycle, so a set that never changed was read in full as often as the poll interval
came round. Reconciliation now answers "is this file still the file I verified" from a `stat`, and
the scrub is the only thing that reads local content on a schedule.

## What reconcile checks now

For each artifact in COMMITTED, REMOTE_DELETE_PENDING, COMPLETE or REMOTE_RETAINED, reconcile
stats the active local copy and compares it with the identity recorded for that path in
`local_content_checks` (migration 0024): inode, size, mtime and ctime. The device number is
stored but not compared, because it changes when a drive is remounted.

- Missing file, directory, or a size that disagrees with the journal's recorded size: invalid, as
  before, with no read.
- Same identity as recorded: valid, no read.
- Same size, different inode, mtime or ctime: valid, and the copy is marked "changed since
  verification". It moves to the front of the scrub's queue, ahead of anything that is merely due.
  Reconcile does not read it.
- No identity recorded yet (every copy after the upgrade, a restored `state.db`, a copy at a new
  path after a move or an encryption): a baseline is taken from `stat`. A baseline does not set
  `content_verified_at`, so the copy still reads as never content verified until the scrub has
  read it, and the coverage figures do not count it.

## What the scrub does with it

The scrub selects changed copies first (`SelectDueChangedFirst`), then the copies that are due,
within `max_per_cycle`. When it hashes a local copy it stats the path before and after the read.
If the two disagree, or the path is gone, the hash it computed is not a claim about the file now
at that path, so the pass is recorded as "could not complete", the copy is marked changed again,
and it is read again soon. This covers a file replaced by a rename while it is being read. A
passing read records the identity it read and clears the change mark. A read that resumed from a
saved position is stamped with the time its first part was read, not the time it finished. A read
that finishes and does not match clears the change mark too, so the copy waits for its backoff
instead of being picked first on every pass; and when it had resumed from a saved position, the
copy is read again from the start before anything is concluded, so one bad read days ago cannot
quarantine a good file.

While other copies are due, the changed ones may take at most half of a day's read budget, so a
large file whose ctime moves every night still leaves the rest of its set a share.

## What stays a full read, and why

- **The delete gate** (`lifecycle.DeleteRemote`) hashes the whole file immediately before any
  remote delete. Nothing destructive relies on the cheaper check.
- **Prune** (`retnd retention apply`) reads the restore point it keeps as last known good in full,
  as op `delete_gate`, before the first delete of a set, and compares it with the journal. A copy
  that fails is quarantined and the plan is made again without it, so older copies are never
  deleted on the strength of it. A restore point that cannot be read holds every delete in the set. A restore point that also has a copy on a medium is still read from its local copy. One that only lives on a medium is not read (a medium costs egress and is only read when an operator asks), so the deletes are held unless a copy of it has a full content read on record from within the set's scrub cadence; an unread medium copy counts for nothing. Every read happens before the apply takes the cycle lock: if the read finds the copy bad, the apply sets it aside under the lock, lets go of it, reads the next restore point, and takes the lock again, so a long read never blocks a cycle. After each read the plan is checked again, and only a change to what would be deleted or kept counts (a scrub recording a good reading does not). A copy that cannot be read holds the deletes and is not read a second time. If the file is unchanged when the lock is taken the earlier read is reused, otherwise it is read again.
- **A row whose own two size records contradict each other** (#662, #663). Reconcile still hashes
  the file to settle it, through the counted reader as op `reconcile`. That row stays
  contradictory until somebody repairs it, so it is the one case where reconcile still reads on
  every pass. I kept it because the point of that code is that a metadata match cannot settle a
  disagreement between two records, and the read only happens for rows that are already known to
  be damaged.
- **`FullContent`** on `reconcile.Deps` (set for sets whose assurance priority is integrity): every
  local copy is hashed through the reader each pass, and a passing hash records the copy as
  content verified, on the copy and on its placement schedule, so the scrub does not read it
  again within its cadence.
- **A journal that cannot store identities** (a test double without the new methods): reconcile falls
  back to the old full hash.

## Where a check is weaker than before

I want these written down because this code decides whether a backup is called good.

1. Silent rot that leaves size, mtime, ctime and inode alone used to be found within one poll
   interval (about 99 minutes on the NAS that reported this) and is now found within the scrub
   cadence, 7 days by default. Any write moves ctime, so a write, a truncation or a replacement is
   still seen on the next cycle without a read. A disk that returns different bytes for an
   unchanged file is the only thing that waits for the scrub.
2. A filesystem that does not report inode or ctime (some SMB and FUSE mounts) records those as
   zero. A zero on either side means "not known" and is left out of the comparison, so size and
   mtime still count and nothing looks changed for ever. On such a mount a write that restores
   mtime and size is invisible until the scrub.
3. A filesystem that reports a different inode number after every mount would look changed once
   per mount. The scrub re-baselines each copy it passes, so that costs one read per copy per
   remount, within the scrub's budget, and does not repeat.
4. A restored older `state.db` carries identities from the past. A file rewritten since then no
   longer matches and is queued for the scrub, which is the safe direction. A restored database
   cannot make a changed file look unchanged unless the file's size, mtime, ctime and inode all
   match what was recorded.
5. Timestamp granularity: a file written twice inside one timestamp tick keeps one identity. The
   tick is a few milliseconds on ext4, xfs and btrfs and up to a second on some network
   filesystems. I considered holding a copy as "changed" while its mtime is within a couple of
   seconds of the read (git's racy-timestamp rule) and left it out: every freshly committed
   backup would be read twice, and the exposure is a write that lands in the same tick as the one
   we recorded and leaves the bytes different, which the scrub still finds within its cadence.
6. Rows left at a path a copy no longer lives at (after a move, or an encryption that leaves the
   old file behind) are ignored: selection and the coverage figures only look at the row whose
   path is the active local placement's location.

## Not proven

I have not run this against a real SMB or FUSE mount, so item 2 and item 3 are argued from what
`stat` returns there, not measured. The delete gate's behaviour is covered by a test that corrupts
a byte, restores mtime and records a matching identity, and expects the delete to be refused.
