package dispatch

import (
	"debug/elf"
	"debug/macho"
	"errors"
	"os"
)

// canRun says why a file can not be run as a program: nobody may, or a part of it is missing.
// Whether it is the right program, somebody else has to check.
func canRun(path string) error {
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return err
	case info.Mode()&0o111 == 0:
		return errors.New("nobody has the right to run it")
	case info.Size() == 0:
		return errors.New("it is empty")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	start := make([]byte, 4)
	if _, err := f.ReadAt(start, 0); err != nil {
		return nil // too short for anything else than a script
	}
	ends, err := programEnds(f, string(start))
	if err != nil {
		return errors.New("it is broken: " + err.Error())
	}
	if ends > uint64(info.Size()) {
		return errors.New("its end is missing")
	}
	return nil
}

// programEnds is where the last part of a program for macOS or Linux ends, or 0 for other files.
func programEnds(f *os.File, start string) (end uint64, err error) {
	switch start {
	case "\xcf\xfa\xed\xfe", "\xce\xfa\xed\xfe":
		m, err := macho.NewFile(f)
		if err != nil {
			return 0, err
		}
		for _, load := range m.Loads {
			if seg, ok := load.(*macho.Segment); ok {
				end = max(end, seg.Offset+seg.Filesz)
			}
		}
	case "\xca\xfe\xba\xbe":
		all, err := macho.NewFatFile(f)
		if err != nil {
			return 0, err
		}
		for _, arch := range all.Arches {
			end = max(end, uint64(arch.Offset)+uint64(arch.Size))
		}
	case elf.ELFMAG:
		e, err := elf.NewFile(f)
		if err != nil {
			return 0, err
		}
		for _, p := range e.Progs {
			end = max(end, p.Off+p.Filesz)
		}
		for _, s := range e.Sections {
			if s.Type != elf.SHT_NOBITS {
				end = max(end, s.Offset+s.FileSize)
			}
		}
	}
	return end, nil
}
