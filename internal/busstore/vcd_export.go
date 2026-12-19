package busstore

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"bus-studio/internal/busdrv"
)

const (
	vcdMaxChannels = 16
	vcdFirstSymbol = '!' // ASCII 33
)

// FormatVCD renders logic analyzer edge events as a standard IEEE 1364 Value Change Dump (.vcd)
// with 1 us timescale, channel definitions, $dumpvars, and coalesced #<t> timestamps.
func FormatVCD(edges []busdrv.LogicEdge, channelNames []string, generatedAt time.Time) string {
	if generatedAt.IsZero() {
		generatedAt = time.Now().UTC()
	}
	chCount := resolveChannelCount(edges, channelNames)
	names := normalizedChannelNames(chCount, channelNames)
	sorted, baseNs := sortAndRebaseEdges(edges)

	var sb strings.Builder
	sb.Grow(256 + len(sorted)*16)
	writeVCDHeader(&sb, generatedAt, names)
	writeVCDTransitions(&sb, sorted, baseNs, chCount)
	return sb.String()
}

// ExportVCD atomically writes an IEEE 1364 .vcd file inside capturesDir with 0600 permissions.
func ExportVCD(capturesDir, name string, edges []busdrv.LogicEdge, channelNames []string) (string, int, error) {
	clean, err := SanitizeFilename(name)
	if err != nil {
		return "", 0, err
	}
	if !strings.HasSuffix(clean, VCDExt) {
		clean += VCDExt
	}
	content := FormatVCD(edges, channelNames, time.Now().UTC())
	dst := filepath.Join(capturesDir, clean)
	if err := atomicWriteFile(dst, []byte(content)); err != nil {
		return "", 0, err
	}
	return dst, len(edges), nil
}

// FormatLogicCSV renders logic edges as a Sigrok/PulseView-compatible CSV with time_us and channel columns.
func FormatLogicCSV(edges []busdrv.LogicEdge, channelNames []string) string {
	chCount := resolveChannelCount(edges, channelNames)
	names := normalizedChannelNames(chCount, channelNames)
	sorted, baseNs := sortAndRebaseEdges(edges)

	var sb strings.Builder
	sb.Grow(128 + len(sorted)*24)
	sb.WriteString("time_us")
	for _, n := range names {
		sb.WriteByte(',')
		sb.WriteString(n)
	}
	sb.WriteByte('\n')

	state := make([]byte, chCount)
	for i := range state {
		state[i] = '0'
	}
	for i := 0; i < len(sorted); {
		tsUs := (sorted[i].TimestampNs - baseNs) / 1000
		for i < len(sorted) && (sorted[i].TimestampNs-baseNs)/1000 == tsUs {
			if int(sorted[i].Channel) < chCount {
				state[sorted[i].Channel] = levelChar(sorted[i].Level)
			}
			i++
		}
		sb.WriteString(strconv.FormatInt(tsUs, 10))
		for _, v := range state {
			sb.WriteByte(',')
			sb.WriteByte(v)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// ExportLogicCSV atomically writes a Sigrok/PulseView .csv file inside capturesDir (0600).
// Returns destination path and number of emitted timestamp rows.
func ExportLogicCSV(capturesDir, name string, edges []busdrv.LogicEdge, channelNames []string) (string, int, error) {
	clean, err := SanitizeFilename(name)
	if err != nil {
		return "", 0, err
	}
	if !strings.HasSuffix(clean, CSVExt) {
		clean += CSVExt
	}
	content := FormatLogicCSV(edges, channelNames)
	dst := filepath.Join(capturesDir, clean)
	if err := atomicWriteFile(dst, []byte(content)); err != nil {
		return "", 0, err
	}
	rows := max(strings.Count(content, "\n")-1, 0)
	return dst, rows, nil
}

func writeVCDHeader(sb *strings.Builder, generatedAt time.Time, names []string) {
	sb.WriteString("$date\n   ")
	sb.WriteString(generatedAt.UTC().Format(time.RFC3339))
	sb.WriteString("\n$end\n$version\n   bus-studio v0.1.0\n$end\n")
	sb.WriteString("$timescale 1us $end\n")
	sb.WriteString("$scope module logic $end\n")
	for i, name := range names {
		fmt.Fprintf(sb, "$var wire 1 %c %s $end\n", byte(vcdFirstSymbol+i), name)
	}
	sb.WriteString("$upscope $end\n$enddefinitions $end\n$dumpvars\n")
	for i := range names {
		sb.WriteByte('0')
		sb.WriteByte(byte(vcdFirstSymbol + i))
		sb.WriteByte('\n')
	}
	sb.WriteString("$end\n")
}

func writeVCDTransitions(sb *strings.Builder, sorted []busdrv.LogicEdge, baseNs int64, chCount int) {
	lastTime := int64(-1)
	for _, e := range sorted {
		if int(e.Channel) >= chCount {
			continue
		}
		tsUs := (e.TimestampNs - baseNs) / 1000
		if tsUs != lastTime {
			sb.WriteByte('#')
			sb.WriteString(strconv.FormatInt(tsUs, 10))
			sb.WriteByte('\n')
			lastTime = tsUs
		}
		sb.WriteByte(levelChar(e.Level))
		sb.WriteByte(byte(vcdFirstSymbol + int(e.Channel)))
		sb.WriteByte('\n')
	}
}

func resolveChannelCount(edges []busdrv.LogicEdge, channelNames []string) int {
	chCount := len(channelNames)
	for _, e := range edges {
		if int(e.Channel)+1 > chCount {
			chCount = int(e.Channel) + 1
		}
	}
	if chCount <= 0 {
		chCount = 1
	}
	return min(chCount, vcdMaxChannels)
}

func normalizedChannelNames(chCount int, raw []string) []string {
	out := make([]string, chCount)
	for i := range chCount {
		name := ""
		if i < len(raw) {
			name = sanitizeVCDIdentifier(raw[i])
		}
		if name == "" {
			name = fmt.Sprintf("CH%d", i)
		}
		out[i] = name
	}
	return out
}

func sanitizeVCDIdentifier(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var sb strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	return sb.String()
}

func sortAndRebaseEdges(edges []busdrv.LogicEdge) ([]busdrv.LogicEdge, int64) {
	if len(edges) == 0 {
		return nil, 0
	}
	cp := slices.Clone(edges)
	slices.SortFunc(cp, func(a, b busdrv.LogicEdge) int {
		if c := cmp.Compare(a.TimestampNs, b.TimestampNs); c != 0 {
			return c
		}
		return cmp.Compare(a.Channel, b.Channel)
	})
	return cp, cp[0].TimestampNs
}

func levelChar(level uint8) byte {
	if level != 0 {
		return '1'
	}
	return '0'
}
