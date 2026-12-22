package main

import (
	"encoding/binary"
	"errors"
	"io"
)

// aviReader takes access units out of ffmpeg's AVI output. AVI is used only as
// framing on this pipe: each chunk states its length and carries the encoder's
// Annex-B bytes unchanged. Raw `-f h264` has no lengths, so the end of a picture
// shows only when the next one starts, which held every picture back by a frame.
type aviReader struct {
	q      pipeBuffer
	inMovi bool // the file headers are behind us
	pad    int  // alignment byte still to be skipped after an odd-sized chunk
}

type auPacket struct {
	data     []byte // complete AU, start codes included; aliases the reader
	keyframe bool   // AU contains an IDR NAL (type 5)
}

// maxAUBytes: one 1080p IDR is well under 1 MiB; more than this is a corrupt stream.
const maxAUBytes = 8 << 20

const (
	aviChunkHeader = 8  // fourcc + little-endian size
	aviListHeader  = 12 // the same plus the list type
)

var errBadAVI = errors.New("avi: malformed encoder output")

// readFrom reads the next piece of ffmpeg stdout and returns the access units it
// completed. They are valid until the next call.
func (r *aviReader) readFrom(src io.Reader) ([]auPacket, error) {
	n, err := r.q.readFrom(src)
	if n == 0 {
		return nil, err
	}
	aus, perr := r.parse()
	if perr != nil {
		return aus, perr
	}
	return aus, err
}

func (r *aviReader) parse() ([]auPacket, error) {
	var out []auPacket
	for {
		buf := r.q.pending()
		if r.pad > 0 && len(buf) > 0 {
			r.pad = 0
			r.q.consume(1)
			continue
		}
		if len(buf) < aviChunkHeader {
			return out, nil
		}
		id := string(buf[:4])
		size := binary.LittleEndian.Uint32(buf[4:8])
		// Neither list has a usable size on a pipe: ffmpeg cannot seek back to
		// fill it in. Step inside and read the chunks one by one.
		if !r.inMovi && (id == "RIFF" || id == "LIST") {
			if len(buf) < aviListHeader {
				return out, nil
			}
			kind := string(buf[8:12])
			if id == "RIFF" || kind == "movi" {
				r.inMovi = kind == "movi"
				r.q.consume(aviListHeader)
				continue
			}
		}
		if size > maxAUBytes {
			return out, errBadAVI
		}
		end := aviChunkHeader + int(size)
		if len(buf) < end {
			return out, nil
		}
		// The payload is complete, so it goes out now. The pad byte is skipped
		// whenever it arrives.
		if r.inMovi && id == "00dc" && size > 0 {
			au := buf[aviChunkHeader:end:end]
			out = append(out, auPacket{data: au, keyframe: isIDR(au)})
		}
		r.pad = int(size & 1)
		r.q.consume(end)
	}
}

// isIDR reports whether the access unit's picture is an IDR. The first slice
// decides, so the scan stops there instead of walking the whole picture.
func isIDR(au []byte) bool {
	for i := 0; i+3 < len(au); i++ {
		if au[i] == 0 && au[i+1] == 0 && au[i+2] == 1 {
			if t := au[i+3] & 0x1F; t >= 1 && t <= 5 {
				return t == 5
			}
			i += 2
		}
	}
	return false
}
