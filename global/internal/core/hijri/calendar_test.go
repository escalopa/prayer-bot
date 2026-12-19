package hijri

import (
	"testing"
	"time"
)

func TestFromGregorianUsesUmmAlQura(t *testing.T) {
	date, err := FromGregorian(time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC), 0)
	if err != nil {
		t.Fatal(err)
	}
	if date != (Date{Day: 6, Month: 5, Year: 1441}) {
		t.Fatalf("unexpected Umm al-Qura date: %+v", date)
	}
}

func TestFromGregorianAppliesRegionalAdjustment(t *testing.T) {
	base := time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC)
	date, err := FromGregorian(base, -1)
	if err != nil {
		t.Fatal(err)
	}
	if date != (Date{Day: 5, Month: 5, Year: 1441}) {
		t.Fatalf("unexpected adjusted date: %+v", date)
	}
}

func TestFromGregorianRejectsUnsafeAdjustment(t *testing.T) {
	if _, err := FromGregorian(time.Now(), 3); err == nil {
		t.Fatal("expected adjustment validation error")
	}
}

// The Hijri date must follow the local calendar day of the input, not the UTC
// day. 5 Jan 2027 is 27 Rajab 1448 (Umm al-Qura) everywhere, at any hour.
func TestFromGregorianUsesLocalCalendarDay(t *testing.T) {
	want := Date{Day: 27, Month: 7, Year: 1448}
	for _, zone := range []string{"Pacific/Kiritimati", "Asia/Tashkent", "Europe/Moscow", "UTC", "America/New_York", "Pacific/Pago_Pago"} {
		location, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		for _, hour := range []int{0, 1, 3, 12, 22, 23} {
			at := time.Date(2027, time.January, 5, hour, 30, 0, 0, location)
			got, err := FromGregorian(at, 0)
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%s %02d:30 local: got %+v, want %+v", zone, hour, got, want)
			}
		}
	}
}
