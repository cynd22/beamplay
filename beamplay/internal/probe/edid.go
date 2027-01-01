package probe

import (
	"fmt"
	"math"
)

// EDIDPeakNits is the monitor's own peak brightness from its EDID: the
// "desired content max luminance" of the CTA-861 HDR static metadata block,
// 50 × 2^(CV/32) nits. ok=false when the EDID has no such block or leaves
// the value out.
func EDIDPeakNits(edid []byte) (nits float64, ok bool) {
	for b := 1; (b+1)*128 <= len(edid); b++ {
		blk := edid[b*128 : (b+1)*128]
		if blk[0] != 0x02 { // CTA-861 extension
			continue
		}
		end := int(blk[2]) // where the detailed timings start
		if end < 4 || end > 127 {
			continue
		}
		for i := 4; i < end; {
			tag, n := blk[i]>>5, int(blk[i]&31)
			if i+1+n > end {
				break
			}
			// Extended tag 6: HDR static metadata. Payload after the
			// extended tag: EOTFs, descriptors, max, max frame-average, min.
			if tag == 7 && n >= 4 && blk[i+1] == 6 {
				cv := blk[i+4]
				if cv == 0 {
					return 0, false
				}
				return 50 * math.Pow(2, float64(cv)/32), true
			}
			i += 1 + n
		}
	}
	return 0, false
}

// ConnectorPeakNits reads the EDID of the connector named output (e.g.
// "DP-1") from sysfs, which needs no privilege and no desktop, and returns
// its peak brightness.
func ConnectorPeakNits(output string) (float64, error) {
	return connectorPeak(output, Connectors())
}

// Use the very same connected monitor for the name check and the peak.
// Another card may still expose an EDID for a disconnected port.
func connectorPeak(output string, list []Connector) (float64, error) {
	if err := CheckName(output, list); err != nil {
		return 0, err
	}
	for _, c := range list {
		if c.Name == output {
			if !c.HDR {
				return 0, fmt.Errorf("%s: no EDID or no HDR peak brightness reported", output)
			}
			return c.PeakNits, nil
		}
	}
	return 0, fmt.Errorf("no connected monitor named %s in %s", output, drmClass)
}
