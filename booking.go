package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
)

const (
	bookingURL     = "https://www.brnoid.cz/cs/vstupenky-tugendhat"
	maxRetries     = 5
	retryDelay     = 300 * time.Millisecond
	eventWaitMax   = 5 * time.Second
	spinnerWaitMax = 10 * time.Second
)

// EnsureBrowser stáhne Chromium pokud ještě není přítomné.
// Volejte před odpočtem, aby stahování nezpozdilo rezervaci.
func EnsureBrowser() {
	launcher.NewBrowser().MustGet()
}

func OpenPage(cfg Config) (*rod.Browser, *rod.Page, error) {
	u := launcher.New().Headless(false).MustLaunch()
	browser := rod.New().ControlURL(u).MustConnect()

	page := browser.MustPage("")

	// Forwarduj browser console.log/warn/error do terminálu
	go page.EachEvent(func(e *proto.RuntimeConsoleAPICalled) {
		prefix := "[browser]"
		switch e.Type {
		case proto.RuntimeConsoleAPICalledTypeWarning:
			prefix = "[browser WARN]"
		case proto.RuntimeConsoleAPICalledTypeError:
			prefix = "[browser ERR]"
		}
		var parts []string
		for _, arg := range e.Args {
			parts = append(parts, arg.Value.String())
		}
		fmt.Printf("%s %s\n", prefix, strings.Join(parts, " "))
	})()

	page.MustNavigate(bookingURL)
	page.MustWaitLoad()
	page.MustWaitLoad()

	// Čekáme až je jQuery UI datepicker skutečně inicializovaný
	if err := waitForDatepicker(page); err != nil {
		browser.MustClose()
		return nil, nil, err
	}

	// Naviguj kalendář na správný měsíc hned při otevření
	if err := navigateToMonth(page, cfg.VisitDate); err != nil {
		fmt.Printf("[OpenPage] navigace selhala: %v\n", err)
	}

	fmt.Println("Stránka načtena, čekám na otevření rezervací...")
	return browser, page, nil
}

func waitForDatepicker(page *rod.Page) error {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		// Čekáme až datepicker vykreslí kalendář do DOM (tabulka s dny)
		result, err := page.Eval(`() => {
			var el = document.querySelector('.event-picker') || document.querySelector('#event-date-picker');
			if (!el) { console.log('[dp] element nenalezen'); return 'no-element'; }
			var calendar = el.querySelector('.ui-datepicker-calendar') || document.querySelector('.ui-datepicker-calendar');
			console.log('[dp] el.class=' + el.className + ' calendar=' + !!calendar);
			return calendar ? 'ready' : 'not-ready';
		}`)
		if err != nil {
			fmt.Printf("[waitForDatepicker] err: %v\n", err)
			time.Sleep(200 * time.Millisecond)
			continue
		}
		val := result.Value.String()
		fmt.Printf("[waitForDatepicker] %s\n", val)
		if val == "ready" {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("datepicker se neinicializoval do 15s")
}

func Execute(page *rod.Page, cfg Config) error {
	// Krok 1: refresh dat
	if err := triggerRefresh(page); err != nil {
		return fmt.Errorf("refresh selhal: %w", err)
	}

	// Krok 2: čekat na dokončení načítání
	if err := waitForSpinnerGone(page); err != nil {
		return fmt.Errorf("spinner timeout: %w", err)
	}

	// Krok 3: vybrat datum (s retry pokud datum ještě není dostupné)
	var events []*rod.Element
	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			fmt.Printf("Pokus %d/%d - datum ještě není dostupné, zkouším znovu...\n", attempt+1, maxRetries)
			if err := triggerRefresh(page); err != nil {
				return err
			}
			waitForSpinnerGone(page) //nolint - best effort
			time.Sleep(retryDelay)
		}

		if err := selectDateByClick(page, cfg.VisitDate); err != nil {
			return fmt.Errorf("výběr data selhal: %w", err)
		}

		var err error
		events, err = waitForEventOptions(page)
		if err == nil {
			break
		}
		if attempt == maxRetries-1 {
			return fmt.Errorf("datum %s není dostupné ani po %d pokusech", cfg.VisitDate.Format("2006-01-02"), maxRetries)
		}
	}

	// Krok 4: vybrat správný event
	eventEl, err := selectEvent(events, cfg.Tour, cfg.Lang, cfg.PreferredTime)
	if err != nil {
		return err
	}
	eventEl.MustClick()

	// DEBUG: vypiš HTML celé events sekce po kliknutí na event, před nastavením počtu vstupenek
	time.Sleep(500 * time.Millisecond)
	if eventsHTML, err2 := page.Eval(`() => {
		var container = document.querySelector('.events-list') || document.querySelector('.event-options') || document.querySelector('.events-container');
		if (container) return container.outerHTML;
		// fallback: všechny event-option elementy
		var opts = document.querySelectorAll('.event-option');
		if (opts.length === 0) return 'NO .event-option FOUND';
		var out = '';
		opts.forEach(function(el) { out += el.outerHTML + '\n---\n'; });
		return out;
	}`); err2 == nil {
		fmt.Printf("[DEBUG events HTML after click]\n%s\n[/DEBUG events HTML after click]\n", eventsHTML.Value.String())
	}

	// Krok 5: nastavit počet vstupenek
	if err := addTickets(page, eventEl, cfg.Tickets, cfg.Product); err != nil {
		return fmt.Errorf("nastavení počtu vstupenek selhalo: %w", err)
	}

	// Krok 6: přidat do košíku
	return submitCart(page)
}

func triggerRefresh(page *rod.Page) error {
	btn, err := page.Timeout(3 * time.Second).Element(".refresh-data")
	if err != nil {
		return fmt.Errorf("refresh tlačítko nenalezeno: %w", err)
	}
	btn.MustClick()
	return nil
}

func waitForSpinnerGone(page *rod.Page) error {
	deadline := time.Now().Add(spinnerWaitMax)
	for time.Now().Before(deadline) {
		spinner, err := page.Element(".loading-events")
		if err != nil {
			return nil
		}
		visible, err := spinner.Visible()
		if err != nil || !visible {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("spinner stále viditelný po %v", spinnerWaitMax)
}

func selectDateByClick(page *rod.Page, visitDate time.Time) error {
	dateStr := visitDate.Format("2006-01-02")
	day := visitDate.Day()

	// Naviguj na správný měsíc (mohlo se změnit po refreshi)
	if err := navigateToMonth(page, visitDate); err != nil {
		return err
	}

	time.Sleep(200 * time.Millisecond)

	// DEBUG: vypiš celé HTML kalendáře před výběrem dne
	if calHTML, err2 := page.Eval(`() => {
		var cal = document.querySelector('.ui-datepicker-calendar');
		return cal ? cal.outerHTML : 'CALENDAR NOT FOUND';
	}`); err2 == nil {
		fmt.Printf("[DEBUG calendar HTML]\n%s\n[/DEBUG calendar HTML]\n", calHTML.Value.String())
	}

	// data-date je na <a>, td bez ui-state-disabled jsou klikatelné
	dayStr := strconv.Itoa(day)
	links, err := page.Elements(".ui-datepicker-calendar td:not(.ui-state-disabled) a[data-date]")
	if err != nil || len(links) == 0 {
		return fmt.Errorf("žádné klikatelné dny v kalendáři nenalezeny")
	}

	for _, link := range links {
		dateAttr, err := link.Attribute("data-date")
		if err != nil || dateAttr == nil {
			continue
		}
		if *dateAttr == dayStr {
			fmt.Printf("[selectDate] klikám na den %d\n", day)
			link.MustClick()
			return nil
		}
	}

	return fmt.Errorf("den %d nenalezen v kalendáři pro %s", day, dateStr)
}

func navigateToMonth(page *rod.Page, target time.Time) error {
	targetYear := target.Year()
	targetMonth := int(target.Month())

	for i := 0; i < 24; i++ { // max 24 kliků = 2 roky dopředu
		// Zjisti aktuálně zobrazený měsíc/rok
		result, err := page.Eval(`() => {
			var m = document.querySelector('.ui-datepicker-month');
			var y = document.querySelector('.ui-datepicker-year');
			if (m && y) return m.value + '/' + y.value;
			// fallback: přečti z textu
			var title = document.querySelector('.ui-datepicker-title');
			return title ? title.innerText : 'unknown';
		}`)
		if err != nil {
			return fmt.Errorf("nelze zjistit aktuální měsíc: %w", err)
		}

		val := result.Value.String()
		fmt.Printf("[navigate] kalendář ukazuje: %s\n", val)

		// Zkus parsovat "M/YYYY" ze select elementů (0-indexed měsíc)
		var curMonth, curYear int
		if n, _ := fmt.Sscanf(val, "%d/%d", &curMonth, &curYear); n == 2 {
			curMonth++ // jQuery UI: 0=leden → +1
			if curYear == targetYear && curMonth == targetMonth {
				fmt.Printf("[navigate] správný měsíc: %d/%d\n", targetMonth, targetYear)
				return nil
			}
		}

		// Klikni next
		nextBtn, err := page.Element(".ui-datepicker-next")
		if err != nil {
			return fmt.Errorf("next tlačítko nenalezeno: %w", err)
		}
		nextBtn.MustClick()
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("nepodařilo se navigovat na %d/%d", targetMonth, targetYear)
}

func waitForEventOptions(page *rod.Page) ([]*rod.Element, error) {
	deadline := time.Now().Add(eventWaitMax)
	for time.Now().Before(deadline) {
		els, err := page.Elements(".event-option")
		if err == nil && len(els) > 0 {
			return els, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil, fmt.Errorf("žádné .event-option elementy se nezobrazily do %v", eventWaitMax)
}

func selectEvent(els []*rod.Element, tour string, lang string, preferredTime string) (*rod.Element, error) {
	tourLower := strings.ToLower(tour)
	langUpper := strings.ToUpper(lang)
	timeLower := strings.ToLower(preferredTime)

	// Vypíšeme dostupné eventy pro přehled
	fmt.Println("Dostupné eventy:")
	for i, el := range els {
		name := eventText(el, ".event-name")
		t := eventText(el, ".event-time")
		full, _ := el.Text()
		langTag := extractLang(full)
		fmt.Printf("  [%s] %s (jazyk: %s)\n", t, name, langTag)
		if i == 0 {
			// Debug: vypiš text prvního eventu pro kontrolu formátu jazyka
			fmt.Printf("  [debug text] %q\n", full)
		}
	}

	for _, el := range els {
		name := strings.ToLower(eventText(el, ".event-name"))
		t := strings.ToLower(eventText(el, ".event-time"))
		full, _ := el.Text()

		if tourLower != "" && !strings.Contains(name, tourLower) {
			continue
		}
		if langUpper != "" && extractLang(full) != langUpper {
			continue
		}
		if timeLower != "" && !strings.Contains(t, timeLower) {
			continue
		}
		return el, nil
	}

	fmt.Printf("VAROVÁNÍ: event tour=%q lang=%q time=%q nenalezen, používám první\n", tour, lang, preferredTime)
	return els[0], nil
}

func extractLang(text string) string {
	upper := strings.ToUpper(text)
	// Najdi "JAZYK" a pak hledej kód jazyka v téže oblasti (emoji může být mezi nimi)
	idx := strings.Index(upper, "JAZYK")
	if idx == -1 {
		return "?"
	}
	// Prohledej 30 znaků za "JAZYK"
	area := upper[idx:]
	if len(area) > 30 {
		area = area[:30]
	}
	for _, lang := range []string{"CS", "EN", "DE", "FR"} {
		if strings.Contains(area, lang) {
			return lang
		}
	}
	return "?"
}

func eventText(el *rod.Element, selector string) string {
	child, err := el.Element(selector)
	if err != nil {
		return ""
	}
	text, err := child.Text()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(text)
}

func addTickets(page *rod.Page, eventEl *rod.Element, count int, product string) error {
	// Countery nejsou uvnitř .event-option — jsou v samostatném formuláři jako items[1], items[2]...
	// Vybraný event má class "chosen"; jeho index v seznamu odpovídá items[idx+1]
	idxRes, err := page.Eval(`() => {
		var chosen = document.querySelector('.event-option.chosen');
		if (!chosen) return -1;
		return Array.from(document.querySelectorAll('.event-option')).indexOf(chosen);
	}`)
	eventIdx := -1
	if err == nil {
		eventIdx = int(idxRes.Value.Int())
	}
	fmt.Printf("[addTickets] index eventu: %d → items[%d]\n", eventIdx, eventIdx+1)

	var plusBtn *rod.Element
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if eventIdx >= 0 {
			btn, err := page.ElementByJS(rod.Eval(fmt.Sprintf(`() => {
				var input = document.querySelector("input[name='items[%d][count]']");
				if (!input) return null;
				var c = input.closest('.counter');
				if (!c) return null;
				return c.querySelector('.counter-plus');
			}`, eventIdx+1)))
			if err == nil && btn != nil {
				if visible, _ := btn.Visible(); visible {
					plusBtn = btn
					break
				}
			}
		} else {
			// Fallback: první viditelný counter-plus
			if btns, err := page.Elements(".counter-plus"); err == nil {
				for _, btn := range btns {
					if visible, _ := btn.Visible(); visible {
						plusBtn = btn
						break
					}
				}
			}
			if plusBtn != nil {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if plusBtn == nil {
		return fmt.Errorf("counter-plus nenalezen pro event index %d", eventIdx)
	}

	// Zjistíme aktuální hodnotu counteru
	var current int
	if eventIdx >= 0 {
		if input, err := page.Element(fmt.Sprintf("input[name='items[%d][count]']", eventIdx+1)); err == nil {
			if val, _ := input.Attribute("value"); val != nil {
				current, _ = strconv.Atoi(*val)
			}
		}
	}

	clicksNeeded := count - current
	if clicksNeeded <= 0 {
		return nil
	}
	for i := 0; i < clicksNeeded; i++ {
		plusBtn.MustClick()
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

func findProduct(eventEl *rod.Element, product string) (*rod.Element, error) {
	products, err := eventEl.Elements(".event-product")
	if err != nil || len(products) == 0 {
		// Zkusíme fallback - třeba jsou produkty přímo v eventu bez třídy
		return eventEl, nil
	}

	if product == "" {
		return products[0], nil
	}

	productLower := strings.ToLower(product)
	for _, p := range products {
		nameEl, err := p.Element(".product-name")
		if err != nil {
			continue
		}
		name, err := nameEl.Text()
		if err != nil {
			continue
		}
		if strings.Contains(strings.ToLower(name), productLower) {
			return p, nil
		}
	}

	// Výpis dostupných typů pro debugging
	fmt.Printf("VAROVÁNÍ: produkt \"%s\" nenalezen. Dostupné typy:\n", product)
	for _, p := range products {
		nameEl, err := p.Element(".product-name")
		if err != nil {
			continue
		}
		name, _ := nameEl.Text()
		fmt.Printf("  - %s\n", name)
	}
	fmt.Println("Používám první dostupný typ.")
	return products[0], nil
}

func submitCart(page *rod.Page) error {
	btn, err := page.Element("[name='addMultiple']")
	if err != nil {
		return fmt.Errorf("tlačítko 'Přidat do košíku' nenalezeno: %w", err)
	}

	// Ověříme že není disabled
	disabled, _ := btn.Attribute("disabled")
	if disabled != nil {
		return fmt.Errorf("tlačítko 'Přidat do košíku' je disabled - zkontrolujte počet vstupenek")
	}

	btn.MustClick()

	// Čekáme na navigaci na stránku košíku
	page.Timeout(10 * time.Second).MustWaitNavigation()
	return nil
}
