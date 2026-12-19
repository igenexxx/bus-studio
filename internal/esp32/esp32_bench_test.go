package esp32

import "testing"

func BenchmarkExtractCrashTensor(b *testing.B) {
	doc := NewCrashDoctor()
	doc.IngestLine("I (0) app: free_heap=248320 psram_free=7912448")
	doc.IngestLine("I (60000) app: free_heap=241766 psram_free=7912448")
	doc.IngestLine("Guru Meditation Error: Core  1 panic'ed (LoadProhibited). Exception was unhandled.")
	doc.IngestLine("EXCCAUSE: 0x0000001c  EXCVADDR: 0x00000014")
	var out [2 * 64]float32

	b.ReportAllocs()
	for b.Loop() {
		ExtractCrashTensor(doc, &out)
	}
}

func BenchmarkExtractAuditTensor(b *testing.B) {
	rom := NewSimROMResponder("esp32s3_nvs")
	raw := rom.flash[0x9000:0xA000]
	var out [2 * 64]float32

	b.ReportAllocs()
	for b.Loop() {
		ExtractAuditTensor(raw, &out)
	}
}
