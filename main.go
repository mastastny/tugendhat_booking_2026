package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"time"
)

type Config struct {
	TargetTime    time.Time
	VisitDate     time.Time
	Tickets       int
	Tour          string
	Lang          string
	PreferredTime string
	Product       string
	PreloadSecs   int
}

func main() {
	var targetTimeStr string
	var visitDateStr string
	var tickets int
	var tour string
	var lang string
	var preferredTime string
	var product string
	var preloadSecs int

	flag.StringVar(&targetTimeStr, "target-time", "", "Kdy se otevřou rezervace (formát: \"2006-01-02 15:04:05\") [povinné]")
	flag.StringVar(&visitDateStr, "visit-date", "", "Datum návštěvy (formát: \"2006-01-02\") [povinné]")
	flag.IntVar(&tickets, "tickets", 2, "Počet vstupenek")
	flag.StringVar(&tour, "tour", "", "Typ prohlídky, např. \"rozšířený\", \"základní okruh\", \"zvenku\" (volitelné, jinak první)")
	flag.StringVar(&lang, "lang", "", "Jazyk prohlídky, např. \"CS\" nebo \"EN\" (volitelné)")
	flag.StringVar(&preferredTime, "preferred-time", "", "Preferovaný čas prohlídky, např. \"10:00\" (volitelné)")
	flag.StringVar(&product, "product", "", "Typ vstupenky, např. \"základní\" nebo \"snížené\" (volitelné, jinak první dostupný)")
	flag.IntVar(&preloadSecs, "preload", 30, "Sekund před otevřením načíst stránku")
	flag.Parse()

	if targetTimeStr == "" || visitDateStr == "" {
		fmt.Fprintln(os.Stderr, "Chyba: --target-time a --visit-date jsou povinné")
		flag.Usage()
		os.Exit(1)
	}

	targetTime, err := time.ParseInLocation("2006-01-02 15:04:05", targetTimeStr, time.Local)
	if err != nil {
		log.Fatalf("Neplatný formát --target-time: %v", err)
	}

	visitDate, err := time.Parse("2006-01-02", visitDateStr)
	if err != nil {
		log.Fatalf("Neplatný formát --visit-date: %v", err)
	}

	if tickets < 1 {
		log.Fatal("--tickets musí být alespoň 1")
	}
	if preloadSecs < 5 {
		log.Fatal("--preload musí být alespoň 5 sekund")
	}

	cfg := Config{
		TargetTime:    targetTime,
		VisitDate:     visitDate,
		Tickets:       tickets,
		Tour:          tour,
		Lang:          lang,
		PreferredTime: preferredTime,
		Product:       product,
		PreloadSecs:   preloadSecs,
	}

	fmt.Println("=== Tugendhat Ticket Bot ===")
	fmt.Printf("Otevření rezervací: %s\n", cfg.TargetTime.Format("2006-01-02 15:04:05"))
	fmt.Printf("Datum návštěvy:     %s\n", cfg.VisitDate.Format("2006-01-02"))
	fmt.Printf("Počet vstupenek:    %d\n", cfg.Tickets)
	if cfg.Tour != "" {
		fmt.Printf("Typ prohlídky:      %s\n", cfg.Tour)
	}
	if cfg.Lang != "" {
		fmt.Printf("Jazyk prohlídky:    %s\n", cfg.Lang)
	}
	if cfg.PreferredTime != "" {
		fmt.Printf("Preferovaný čas:    %s\n", cfg.PreferredTime)
	}
	if cfg.Product != "" {
		fmt.Printf("Typ vstupenky:      %s\n", cfg.Product)
	}
	fmt.Printf("Přednačtení:        %ds před otevřením\n", cfg.PreloadSecs)
	fmt.Println()

	fmt.Print("Kontroluji browser... ")
	EnsureBrowser()
	fmt.Println("OK")
	fmt.Println()

	preloadAt := cfg.TargetTime.Add(-time.Duration(cfg.PreloadSecs) * time.Second)
	countdown(preloadAt)

	fmt.Println("Spouštím browser a načítám stránku...")
	browser, page, err := OpenPage(cfg)
	if err != nil {
		log.Fatalf("Nelze načíst stránku: %v", err)
	}

	earlyFireAt := cfg.TargetTime.Add(-200 * time.Millisecond)
	time.Sleep(time.Until(earlyFireAt))

	fmt.Println("SPOUŠTÍM REZERVACI!")
	if err := Execute(page, cfg); err != nil {
		log.Fatalf("Chyba při rezervaci: %v", err)
	}

	fmt.Println()
	fmt.Println("*** VSTUPENKY PŘIDÁNY DO KOŠÍKU! ***")
	fmt.Println("Dokončete nákup v okně prohlížeče.")
	fmt.Println("Stiskněte Enter pro zavření prohlížeče...")
	fmt.Scanln()
	browser.MustClose()
}

func countdown(until time.Time) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		remaining := time.Until(until)
		if remaining <= 0 {
			return
		}
		h := int(remaining.Hours())
		m := int(remaining.Minutes()) % 60
		s := int(remaining.Seconds()) % 60
		fmt.Printf("\rČekám na přednačtení... T-%02d:%02d:%02d  ", h, m, s)
		<-ticker.C
	}
}
