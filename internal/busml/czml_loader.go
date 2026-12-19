package busml

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
)

const (
	czmlMagic      = "CZML"
	czmlVersion    = 1
	czmlHeaderSize = 64
	czmlLayerHdr   = 18
	czmlMaxBytes   = 2 * 1024 * 1024

	opConv1D          uint8 = 1
	opDepthwiseConv1D uint8 = 2
	opPointwiseConv1D uint8 = 3
	opLinear          uint8 = 4

	actNone  uint8 = 0
	actReLU6 uint8 = 1
	actTanh  uint8 = 2
)

var (
	// ErrInvalidCZML indicates a malformed .czml binary or invalid layer topology.
	ErrInvalidCZML = errors.New("busml: invalid czml model")
	// ErrChecksum indicates the SHA-256 body digest does not match the header.
	ErrChecksum = errors.New("busml: czml sha256 checksum mismatch")
	// ErrDomain indicates the model domain ID does not match the requested domain.
	ErrDomain = errors.New("busml: czml domain mismatch")
	// ErrModelTooHuge indicates the model payload exceeds the 2 MiB RAM safety cap.
	ErrModelTooHuge = errors.New("busml: czml exceeds 2 MiB safety cap")
)

// Layer holds one quantized per-output-channel INT8 neural layer (Conv1D, DW, PW, or Linear).
type Layer struct {
	OpType, Activation                uint8
	InChannels, OutChannels           uint16
	KernelSize, Stride, Dilation, Pad uint8
	InScale, OutScale                 float32
	WeightScales, Biases              []float32
	Weights                           []int8
}

// CZMLModel is a loaded, SHA-256 verified INT8 neural model.
type CZMLModel struct {
	Domain, Version, Flags uint16
	SHA256Hex, Source      string
	ByteSize               int
	TempFine, TempCoarse   float32
	Labels                 []string
	Layers                 []Layer
}

// ModelInfo summarizes a loaded model for UI, --probe, and MCP status endpoints.
type ModelInfo struct {
	Name     string   `json:"name"`
	Domain   uint16   `json:"domain"`
	Version  uint16   `json:"version"`
	SHA256   string   `json:"sha256"`
	Source   string   `json:"source"`
	Classes  []string `json:"classes"`
	ByteSize int      `json:"byte_size"`
}

// LoadCZMLBytes validates header, SHA-256 integrity, domain ID, and layer geometry.
func LoadCZMLBytes(data []byte, wantDomain uint16) (*CZMLModel, error) {
	dom, mver, flags, sum, err := parseAndVerifyHeader(data, wantDomain)
	if err != nil {
		return nil, err
	}
	le := binary.LittleEndian
	body := data[czmlHeaderSize:]
	labels, pos, err := decodeLabels(body, int(le.Uint16(data[60:62])))
	if err != nil {
		return nil, err
	}
	layers, pos, err := decodeLayers(body, pos, int(le.Uint16(data[62:64])))
	if err != nil {
		return nil, err
	}
	if pos != len(body) {
		return nil, fmt.Errorf("%w: trailing bytes (%d)", ErrInvalidCZML, len(body)-pos)
	}
	m := &CZMLModel{
		Domain: dom, Version: mver, Flags: flags,
		SHA256Hex:  hex.EncodeToString(sum[:]),
		ByteSize:   len(data),
		TempFine:   sanitizeTemp(dom, math.Float32frombits(le.Uint32(data[48:52]))),
		TempCoarse: sanitizeTemp(dom, math.Float32frombits(le.Uint32(data[52:56]))),
		Labels:     labels, Layers: layers,
	}
	if validate, ok := domainValidators[dom]; ok {
		if err := validate(m); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func parseAndVerifyHeader(data []byte, wantDomain uint16) (dom, mver, flags uint16, sum [32]byte, err error) {
	if len(data) < czmlHeaderSize {
		return 0, 0, 0, sum, fmt.Errorf("%w: truncated header (%d bytes)", ErrInvalidCZML, len(data))
	}
	if len(data) > czmlMaxBytes {
		return 0, 0, 0, sum, ErrModelTooHuge
	}
	le := binary.LittleEndian
	ver, dom, mver, flags := le.Uint16(data[4:6]), le.Uint16(data[6:8]), le.Uint16(data[8:10]), le.Uint16(data[10:12])
	bodyLen, reserved := uint64(le.Uint32(data[12:16])), le.Uint32(data[56:60])
	if string(data[0:4]) != czmlMagic || ver != czmlVersion || reserved != 0 ||
		uint64(czmlHeaderSize)+bodyLen != uint64(len(data)) {
		return 0, 0, 0, sum, fmt.Errorf("%w: header mismatch (ver=%d reserved=%d)", ErrInvalidCZML, ver, reserved)
	}
	if wantDomain != 0 && dom != wantDomain {
		return 0, 0, 0, sum, fmt.Errorf("%w: got %d want %d", ErrDomain, dom, wantDomain)
	}
	sum = sha256.Sum256(data[czmlHeaderSize:])
	if !bytes.Equal(sum[:], data[16:48]) {
		return 0, 0, 0, sum, ErrChecksum
	}
	return dom, mver, flags, sum, nil
}

func decodeLabels(body []byte, count int) ([]string, int, error) {
	labels := make([]string, count)
	pos := 0
	for i := range count {
		if pos >= len(body) || pos+1+int(body[pos]) > len(body) {
			return nil, 0, fmt.Errorf("%w: truncated label %d", ErrInvalidCZML, i)
		}
		ln := int(body[pos])
		labels[i] = string(body[pos+1 : pos+1+ln])
		pos += 1 + ln
	}
	return labels, pos, nil
}

func decodeLayers(body []byte, pos, count int) ([]Layer, int, error) {
	layers := make([]Layer, count)
	var err error
	for i := range count {
		layers[i], pos, err = decodeLayer(body, pos)
		if err != nil {
			return nil, 0, err
		}
	}
	return layers, pos, nil
}

func sanitizeTemp(dom uint16, v float32) float32 {
	bad := math.IsNaN(float64(v)) || math.IsInf(float64(v), 0)
	if dom == DomainBusPowerAE {
		if bad || v < 0 {
			return 0
		}
		return v
	}
	if bad || v <= 0 {
		return 1.0
	}
	return v
}

func decodeLayer(body []byte, pos int) (Layer, int, error) {
	if pos+czmlLayerHdr > len(body) {
		return Layer{}, 0, fmt.Errorf("%w: truncated layer header", ErrInvalidCZML)
	}
	le := binary.LittleEndian
	ly := Layer{
		OpType:      body[pos],
		Activation:  body[pos+1],
		InChannels:  le.Uint16(body[pos+2 : pos+4]),
		OutChannels: le.Uint16(body[pos+4 : pos+6]),
		KernelSize:  body[pos+6],
		Stride:      body[pos+7],
		Dilation:    body[pos+8],
		Pad:         body[pos+9],
		InScale:     math.Float32frombits(le.Uint32(body[pos+10 : pos+14])),
		OutScale:    math.Float32frombits(le.Uint32(body[pos+14 : pos+18])),
	}
	pos += czmlLayerHdr
	if ly.Activation > actTanh || ly.InChannels == 0 || ly.OutChannels == 0 {
		return Layer{}, 0, fmt.Errorf("%w: invalid layer op=%d act=%d", ErrInvalidCZML, ly.OpType, ly.Activation)
	}
	wCnt, err := layerWeightCount(ly)
	if err != nil {
		return Layer{}, 0, err
	}
	oc := int(ly.OutChannels)
	if int64(pos)+int64(oc)*8+wCnt > int64(len(body)) {
		return Layer{}, 0, fmt.Errorf("%w: truncated layer weights", ErrInvalidCZML)
	}
	ly.WeightScales = make([]float32, oc)
	ly.Biases = make([]float32, oc)
	ly.Weights = make([]int8, int(wCnt))
	for i := range oc {
		ly.WeightScales[i] = math.Float32frombits(le.Uint32(body[pos+i*4 : pos+i*4+4]))
		ly.Biases[i] = math.Float32frombits(le.Uint32(body[pos+oc*4+i*4 : pos+oc*4+i*4+4]))
	}
	pos += oc * 8
	for i := range int(wCnt) {
		ly.Weights[i] = int8(body[pos+i])
	}
	return ly, pos + int(wCnt), nil
}

func layerWeightCount(ly Layer) (int64, error) {
	oc, ic, k := int64(ly.OutChannels), int64(ly.InChannels), int64(ly.KernelSize)
	switch ly.OpType {
	case opConv1D:
		if k == 0 {
			return 0, fmt.Errorf("%w: conv1d k=0", ErrInvalidCZML)
		}
		return oc * ic * k, nil
	case opDepthwiseConv1D:
		if k == 0 || ic != oc {
			return 0, fmt.Errorf("%w: dwconv1d ic=%d oc=%d k=%d", ErrInvalidCZML, ic, oc, k)
		}
		return oc * k, nil
	case opPointwiseConv1D, opLinear:
		return oc * ic, nil
	default:
		return 0, fmt.Errorf("%w: unsupported op=%d", ErrInvalidCZML, ly.OpType)
	}
}
