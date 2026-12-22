package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os/exec"
	"testing"
	"time"
)

// testAU builds one Annex-B picture: SPS, PPS, SEI, then two slice NALs of the
// same picture (the sliced shape x264 zerolatency produces).
func testAU(idr bool, payload int) []byte {
	sc := []byte{0, 0, 0, 1}
	nalType := byte(0x41) // non-IDR slice
	if idr {
		nalType = 0x65
	}
	var au []byte
	au = append(au, sc...)
	au = append(au, 0x67)
	au = append(au, bytes.Repeat([]byte{0x11}, 16)...)
	au = append(au, sc...)
	au = append(au, 0x68)
	au = append(au, bytes.Repeat([]byte{0x22}, 8)...)
	au = append(au, sc...)
	au = append(au, 0x06)
	au = append(au, bytes.Repeat([]byte{0x33}, 4)...)
	// First slice of the picture: first_mb_in_slice == 0 (high bit set).
	au = append(au, sc...)
	au = append(au, nalType)
	au = append(au, 0x88)
	au = append(au, bytes.Repeat([]byte{0x44}, payload)...)
	// Second slice of the same picture: high bit clear, so this is not a
	// boundary.
	au = append(au, sc...)
	au = append(au, nalType)
	au = append(au, 0x04)
	au = append(au, bytes.Repeat([]byte{0x55}, payload/2)...)
	return au
}

// emittedAU is one AU copied out of the reader, because an emitted AU only lives
// until the next read.
type emittedAU struct {
	data     []byte
	keyframe bool
}

func drainAUs(dst []emittedAU, aus []auPacket) []emittedAU {
	for _, au := range aus {
		dst = append(dst, emittedAU{data: append([]byte(nil), au.data...), keyframe: au.keyframe})
	}
	return dst
}

func aviChunk(id string, payload []byte) []byte {
	b := append([]byte(id), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(payload)))
	b = append(b, payload...)
	if len(payload)&1 == 1 {
		b = append(b, 0)
	}
	return b
}

// aviHead is the shape ffmpeg writes to a pipe: list sizes it could not go back
// and fill in, a header list and padding before the picture data.
func aviHead() []byte {
	b := []byte("RIFF\xff\xff\xff\xffAVI ")
	b = append(b, aviChunk("LIST", append([]byte("hdrl"), make([]byte, 64)...))...)
	b = append(b, aviChunk("JUNK", make([]byte, 33))...)
	return append(b, "LIST\xff\xff\xff\xffmovi"...)
}

// readAll feeds stream in pieces of chunk bytes until EOF or an error.
func readAll(r *aviReader, stream []byte, chunk int) ([]emittedAU, error) {
	var got []emittedAU
	src := &chunkReader{data: stream, chunk: chunk}
	for {
		aus, err := r.readFrom(src)
		got = drainAUs(got, aus)
		if err == io.EOF {
			return got, nil
		}
		if err != nil {
			return got, err
		}
	}
}

func TestAVIReaderArbitraryChunking(t *testing.T) {
	stream := aviHead()
	var want [][]byte
	for i := range 12 {
		au := testAU(i%4 == 0, 40+i) // both odd and even sizes
		want = append(want, au)
		stream = append(stream, aviChunk("00dc", au)...)
	}
	for _, chunk := range []int{1, 3, 7, 64, 4096, len(stream)} {
		got, err := readAll(&aviReader{}, stream, chunk)
		if err != nil {
			t.Fatalf("chunk %d: %v", chunk, err)
		}
		if len(got) != len(want) {
			t.Fatalf("chunk %d: emitted %d AUs, want %d", chunk, len(got), len(want))
		}
		for i := range want {
			if !bytes.Equal(got[i].data, want[i]) {
				t.Fatalf("chunk %d: AU %d differs from what the encoder wrote", chunk, i)
			}
			if got[i].keyframe != (i%4 == 0) {
				t.Fatalf("chunk %d: AU %d keyframe=%v", chunk, i, got[i].keyframe)
			}
		}
	}
}

// The reason this reader exists: a picture is out as soon as its own bytes are,
// without the next picture and without even its pad byte.
func TestAVIReaderEmitsWithoutSuccessor(t *testing.T) {
	au := testAU(true, 100)
	if len(au)&1 == 0 {
		au = append(au, 0x55)
	}
	chunk := aviChunk("00dc", au)
	r := &aviReader{}
	got, err := readAll(r, append(aviHead(), chunk[:len(chunk)-2]...), 1<<16)
	if err != nil || len(got) != 0 {
		t.Fatalf("one byte short: emitted %d AUs, err %v", len(got), err)
	}
	got, _ = readAll(r, chunk[len(chunk)-2:len(chunk)-1], 1<<16)
	if len(got) != 1 || !bytes.Equal(got[0].data, au) {
		t.Fatalf("complete picture not emitted on its last byte (got %d)", len(got))
	}
	// The late pad byte must not shift the next chunk.
	got, err = readAll(r, append([]byte{0}, aviChunk("00dc", testAU(false, 10))...), 1<<16)
	if err != nil || len(got) != 1 || got[0].keyframe {
		t.Fatalf("after the pad byte: %d AUs, err %v", len(got), err)
	}
}

func TestAVIReaderSkipsOtherChunks(t *testing.T) {
	stream := aviHead()
	stream = append(stream, aviChunk("00dc", nil)...) // a repeated frame carries no data
	stream = append(stream, aviChunk("JUNK", make([]byte, 7))...)
	stream = append(stream, aviChunk("00dc", testAU(false, 20))...)
	got, err := readAll(&aviReader{}, stream, 5)
	if err != nil || len(got) != 1 {
		t.Fatalf("emitted %d AUs, err %v; want the one real picture", len(got), err)
	}
}

func TestAVIReaderRefusesOversizedChunk(t *testing.T) {
	stream := append(aviHead(), "00dc\xff\xff\xff\xff"...)
	if _, err := readAll(&aviReader{}, stream, 1<<16); !errors.Is(err, errBadAVI) {
		t.Fatalf("err = %v, want errBadAVI", err)
	}
}

func TestAVIReaderZeroLengthReads(t *testing.T) {
	r := &aviReader{}
	if _, err := r.readFrom(&stallReader{}); err != io.ErrNoProgress {
		t.Fatalf("readFrom: %v, want io.ErrNoProgress", err)
	}
}

func TestAVIReaderBufferReuse(t *testing.T) {
	chunk := aviChunk("00dc", testAU(false, 4096))
	r := &aviReader{}
	if _, err := readAll(r, aviHead(), 1<<16); err != nil {
		t.Fatal(err)
	}
	src := bytes.NewReader(nil)
	step := func() {
		src.Reset(chunk)
		if aus, err := r.readFrom(src); err != nil || len(aus) != 1 {
			t.Fatalf("%d AUs, err %v", len(aus), err)
		}
	}
	step()
	size := cap(r.q.buf)
	// The one allocation is the result slice: no picture is copied.
	if allocs := testing.AllocsPerRun(100, step); allocs > 1 {
		t.Fatalf("steady-state read allocated %v times, want <= 1", allocs)
	}
	if cap(r.q.buf) != size {
		t.Fatalf("buffer grew from %d to %d in steady state", size, cap(r.q.buf))
	}
}

// TestEncoderEmitsEveryFedFrame runs the real encoder: with stdin still open and
// nothing more fed, every picture must come out, and every keyframe must carry
// its own parameter sets so a viewer can start on it.
func TestEncoderEmitsEveryFedFrame(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Fatalf("ffmpeg not on PATH: %v", err)
	}
	const w, h, frames = 320, 240, 60 // more than one 2 s GOP
	cmd, stdin, stdout, _, _, _, _, err := startEncoder(w, h, 25, 1000, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	got := make(chan emittedAU, frames)
	go func() {
		r := &aviReader{}
		for {
			aus, err := r.readFrom(stdout)
			for _, au := range drainAUs(nil, aus) {
				got <- au
			}
			if err != nil {
				return
			}
		}
	}()
	pix := make([]byte, w*h*4)
	keys := 0
	for i := range frames {
		fillAnimatedFrame(pix, w, h, i)
		if _, err := stdin.Write(pix); err != nil {
			t.Fatal(err)
		}
		select {
		case au := <-got:
			if au.keyframe {
				keys++
				if !bytes.Contains(au.data, []byte{0, 0, 1, 0x67}) {
					t.Fatalf("keyframe %d has no SPS", i)
				}
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("picture %d did not come out until another frame was fed", i)
		}
	}
	if keys < 2 {
		t.Fatalf("saw %d keyframes, want the first and the periodic one", keys)
	}
}

// FuzzAVIReader: never panic, never invent or reorder bytes, stay bounded.
func FuzzAVIReader(f *testing.F) {
	f.Add([]byte{})
	f.Add(aviHead())
	f.Add(append(aviHead(), aviChunk("00dc", testAU(true, 41))...))
	f.Add(append(aviHead(), "00dc\xff\xff\xff\x7f"...))
	f.Add([]byte("LIST\x04\x00\x00\x00movi00dc\x01\x00\x00\x00a"))
	f.Fuzz(func(t *testing.T, data []byte) {
		r := &aviReader{}
		got, _ := readAll(r, data, 63)
		cursor := 0
		for _, au := range got {
			idx := bytes.Index(data[cursor:], au.data)
			if len(au.data) == 0 || idx < 0 {
				t.Fatalf("AU of %d bytes is not in the input after offset %d", len(au.data), cursor)
			}
			cursor += idx + len(au.data)
		}
		if n := len(r.q.pending()); n > maxAUBytes+aviChunkHeader {
			t.Fatalf("buffered %d bytes", n)
		}
	})
}
