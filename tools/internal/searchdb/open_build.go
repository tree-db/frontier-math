//go:build !(js && wasm)

package searchdb

import "treedb.dev"

const buildValueLogMaxSegmentBytes int64 = 32 << 20 // 32 MiB

// OpenForBuild opens a writable TreeDB configured for compact packing:
// WAL-off relaxed profile with ValueLog.PointerThreshold=64 so index.db stays
// tiny in browser Wasm heap while values are compressed in <= 32 MiB segments
// under value_vlog/ and leaf_vlog/.
func OpenForBuild(dir string) (*treedb.DB, error) {
	opts := treedb.OptionsFor(treedb.ProfileNoWALFast, dir)
	opts.ValueLog.PointerThreshold = 64
	opts.ValueLog.Generational.Policy = treedb.ValueLogGenerationHotWarmCold
	opts.ValueLog.Generational.HotSegmentTargetBytes = buildValueLogMaxSegmentBytes
	opts.ValueLog.Generational.WarmSegmentTargetBytes = buildValueLogMaxSegmentBytes
	opts.ValueLog.Generational.ColdSegmentTargetBytes = buildValueLogMaxSegmentBytes
	opts.ValueLog.Generational.LeafSegmentTargetBytes = buildValueLogMaxSegmentBytes
	return treedb.Open(opts)
}
