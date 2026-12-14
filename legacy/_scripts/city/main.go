// Command city scrapes a yearly prayer schedule from 5namaz.com and writes it
// as a CSV in the format the loader function parses:
//
//	date, fajr, shuruq, dhuhr, asr, maghrib, isha
//	d/m/yyyy, HH:MM, HH:MM, HH:MM, HH:MM, HH:MM, HH:MM
//
// Asr uses the Hanafi column (the site also shows Shafi'i). Upload the result
// to the data bucket as data/<bot_id>.csv to trigger the loader.
//
// Examples:
//
//	go run . -city innopolis -year 2027 -out innopolis-2027.csv
//	go run . -city kazan -year 2027 -dhuhr 12:00 -out kazan-2027.csv
package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/antchfx/htmlquery"
	"golang.org/x/net/html"
)

const (
	// endpointURL takes the location path (region/city, or just the city for
	// federal cities such as Moscow), year and lower-case English month.
	endpointURL = "https://5namaz.com/russia/%s/%d-%s/"
	header      = "День,ФАЖР,ВОСХОД,ЗУХР,АСР,МАГРИБ,ИША"

	// Table columns: date, fajr, shuruq, dhuhr, asr (shafi'i), asr (hanafi),
	// maghrib, isha.
	tableColumns = 8
)

var (
	// prayerColumns pick fajr, shuruq, dhuhr, asr, maghrib, isha for each
	// Asr school (the site shows both Asr columns).
	prayerColumns = map[string][]int{
		"hanafi": {1, 2, 3, 5, 6, 7},
		"shafii": {1, 2, 3, 4, 6, 7},
	}
	// The site appends a "*" footnote to Fajr/Isha on days it adjusts them for
	// high latitude (short summer nights); the time itself is still valid.
	clockPattern = regexp.MustCompile(`^([01]?\d|2[0-3]):([0-5]\d)\*?$`)
)

func main() {
	var (
		region = flag.String("region", "respublika_tatarstan", `5namaz.com region slug; "" for federal cities (e.g. -region "" -city moskva)`)
		city   = flag.String("city", "", "5namaz.com city slug, e.g. kazan or innopolis")
		year   = flag.Int("year", time.Now().Year()+1, "schedule year")
		out    = flag.String("out", "", "output CSV path (default <city>-<year>.csv)")
		dhuhr  = flag.String("dhuhr", "", "optional fixed Dhuhr clock (HH:MM) replacing the site value")
		asr    = flag.String("asr", "hanafi", "Asr column: hanafi or shafii")
		delay  = flag.Duration("delay", 500*time.Millisecond, "pause between month requests")
	)
	flag.Parse()

	if *city == "" {
		log.Fatal("-city is required")
	}
	if *dhuhr != "" {
		fixed, err := normalizeClock(*dhuhr)
		if err != nil {
			log.Fatalf("-dhuhr: %v", err)
		}
		*dhuhr = fixed
	}
	columns, ok := prayerColumns[*asr]
	if !ok {
		log.Fatalf("-asr must be hanafi or shafii, got %q", *asr)
	}
	if *out == "" {
		*out = fmt.Sprintf("%s-%d.csv", *city, *year)
	}

	location := strings.Trim(*region+"/"+*city, "/")
	client := &http.Client{Timeout: 30 * time.Second}
	rows := make([][]string, 0, 366)
	for month := time.January; month <= time.December; month++ {
		url := fmt.Sprintf(endpointURL, location, *year, strings.ToLower(month.String()))
		monthRows, err := scrapeMonth(client, url, *year, month, columns)
		if err != nil {
			log.Fatalf("%s %d: %v", month, *year, err)
		}
		if *dhuhr != "" {
			for _, row := range monthRows {
				row[3] = *dhuhr
			}
		}
		rows = append(rows, monthRows...)
		time.Sleep(*delay)
	}

	clampWraps(rows)
	if err := validateOrder(rows); err != nil {
		log.Fatal(err)
	}

	if err := writeCSV(*out, rows); err != nil {
		log.Fatal(err)
	}
	log.Printf("wrote %d days to %s", len(rows), *out)
}

func scrapeMonth(client *http.Client, url string, year int, month time.Month, columns []int) ([][]string, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}

	doc, err := html.Parse(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", url, err)
	}

	// The page labels its table with the month it shows, e.g. "2027-1".
	tablePath := fmt.Sprintf(`//table[@data-namaz-month="%d-%d"]`, year, int(month))
	table := htmlquery.FindOne(doc, tablePath)
	if table == nil {
		return nil, fmt.Errorf("no schedule table %s at %s (page layout changed?)", tablePath, url)
	}

	daysInMonth := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	trs := htmlquery.Find(table, "./tbody/tr")
	if len(trs) != daysInMonth {
		return nil, fmt.Errorf("got %d rows, want %d", len(trs), daysInMonth)
	}

	rows := make([][]string, 0, daysInMonth)
	for i, tr := range trs {
		cells := htmlquery.Find(tr, "./td")
		if len(cells) != tableColumns {
			return nil, fmt.Errorf("row %d: got %d cells, want %d", i+1, len(cells), tableColumns)
		}

		dayField := strings.Fields(htmlquery.InnerText(cells[0]))
		if len(dayField) == 0 {
			return nil, fmt.Errorf("row %d: empty date cell", i+1)
		}
		day, err := strconv.Atoi(dayField[0])
		if err != nil || day != i+1 {
			return nil, fmt.Errorf("row %d: unexpected day %q", i+1, dayField[0])
		}

		row := []string{fmt.Sprintf("%d/%d/%d", day, int(month), year)}
		for _, column := range columns {
			clock, err := normalizeClock(htmlquery.InnerText(cells[column]))
			if err != nil {
				return nil, fmt.Errorf("day %d column %d: %w", day, column, err)
			}
			row = append(row, clock)
		}
		rows = append(rows, row)
	}

	return rows, nil
}

// clampWraps fixes days around the site's switch to its summer high-latitude
// rule, where a time crosses midnight. The loader combines every clock with the
// row's own date, so such values would land out of order:
//   - Fajr listed late in the evening (e.g. 23:57) belongs to the night before;
//     it is clamped to 00:00 (a few minutes late).
//   - Isha listed after midnight (e.g. 00:17) belongs to the next date; it is
//     clamped to 23:59 (a few minutes early).
func clampWraps(rows [][]string) {
	for _, row := range rows {
		if clockMinutes(row[1]) > clockMinutes(row[2]) { // fajr after shuruq
			log.Printf("WARN %s: fajr %s is on the previous evening; clamped to 00:00", row[0], row[1])
			row[1] = "00:00"
		}
		if clockMinutes(row[6]) < clockMinutes(row[5]) { // isha before maghrib
			log.Printf("WARN %s: isha %s is after midnight; clamped to 23:59", row[0], row[6])
			row[6] = "23:59"
		}
	}
}

// validateOrder requires fajr < shuruq < dhuhr < asr < maghrib < isha on
// every day, which the bot's reminders and /next rely on.
func validateOrder(rows [][]string) error {
	for _, row := range rows {
		for i := 2; i < len(row); i++ {
			if clockMinutes(row[i-1]) >= clockMinutes(row[i]) {
				return fmt.Errorf("%s: prayer times out of order: %v", row[0], row[1:])
			}
		}
	}
	return nil
}

// clockMinutes converts an already normalized HH:MM clock to minutes.
func clockMinutes(clock string) int {
	hour, _ := strconv.Atoi(clock[:2])
	minute, _ := strconv.Atoi(clock[3:])
	return hour*60 + minute
}

// normalizeClock validates H:MM / HH:MM and returns zero-padded HH:MM.
func normalizeClock(value string) (string, error) {
	match := clockPattern.FindStringSubmatch(strings.TrimSpace(value))
	if match == nil {
		return "", fmt.Errorf("invalid clock %q", value)
	}
	hour, _ := strconv.Atoi(match[1])
	return fmt.Sprintf("%02d:%s", hour, match[2]), nil
}

func writeCSV(path string, rows [][]string) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()

	writer := csv.NewWriter(file)
	if err := writer.Write(strings.Split(header, ",")); err != nil {
		return err
	}
	if err := writer.WriteAll(rows); err != nil {
		return err
	}
	return file.Sync()
}
