package gps

import (
	"math"
	"testing"
	"time"
)

func TestSentences(t *testing.T) {
	var f Fix
	now := time.Now()
	for _, s := range []string{
		checksum("GPGSV,3,1,11,10,63,137,17,07,61,098,15,05,59,290,20,08,54,157,30"),
		checksum("GPGGA,172814.0,3723.46587704,N,12202.26957864,W,2,6,1.2,18.893,M,-25.669,M,2.0,0031"),
		checksum("GPRMC,172814.0,A,3723.46587704,N,12202.26957864,W,0.5,54.7,191194,020.3,E"),
	} {
		fields, ok := validSentence(s)
		if !ok {
			t.Fatalf("rejected %s", s)
		}
		f.apply(fields, now)
	}
	if math.Abs(f.Lat-37.391098) > 1e-5 || math.Abs(f.Lon+122.037826) > 1e-5 || f.Sats != 6 || f.InView != 11 || f.Accuracy != 6 || f.Alt != 18.893 {
		t.Fatalf("%+v", f)
	}
	if f.Speed != 0.9 || f.Time.Year() != 1994 {
		t.Fatalf("speed or time: %+v", f)
	}
	if _, ok := validSentence("$GPGGA,172814.0,3723.46587704,N*00"); ok {
		t.Fatal("bad checksum accepted")
	}
	var empty Fix
	fields, _ := validSentence(checksum("GPGGA,000000,,,,,0,00,99.99,,,,,,"))
	if empty.apply(fields, now) {
		t.Fatal("a receiver without a fix reported a position")
	}
}

func checksum(body string) string {
	var x byte
	for i := 0; i < len(body); i++ {
		x ^= body[i]
	}
	const hex = "0123456789ABCDEF"
	return "$" + body + "*" + string(hex[x>>4]) + string(hex[x&15])
}
