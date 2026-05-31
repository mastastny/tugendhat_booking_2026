# Tugendhat Ticket Bot

Automated ticket booking for Vila Tugendhat (brnoid.cz). The bot waits for reservations to open, selects the date, tour type, and adds tickets to the cart — you complete the purchase yourself in the browser.

## Requirements

- Go 1.22+
- `go mod tidy && go build -o tugendhat .`

## Usage

```
./tugendhat \
  --target-time  "2026-03-15 21:14:20" \
  --visit-date   "2026-06-04" \
  --tickets      2 \
  --tour         "Rozšířený okruh" \
  --lang         "EN" \
  --preferred-time "12:00"
```

## Parameters

| Parameter | Required | Default | Description |
|---|---|---|---|
| `--target-time` | ✓ | — | When reservations open (`"2006-01-02 15:04:05"`) |
| `--visit-date` | ✓ | — | Date of visit (`"2006-01-02"`) |
| `--tickets` | | `2` | Number of tickets |
| `--tour` | | first | Tour type, e.g. `"Rozšířený okruh"`, `"Základní okruh"`, `"Vila zvenku"` |
| `--lang` | | first | Tour language: `CS`, `EN`, `DE` |
| `--preferred-time` | | first available | Tour time filter, e.g. `"10:00"`. If the requested time is unavailable, the bot picks the first one and prints a warning. |
| `--preload` | | `30` | Seconds before opening time to load the page |

## Flow

1. Bot downloads Chromium (first run only)
2. Counts down to `--target-time - preload` seconds
3. Opens the browser and loads the page
4. At the right moment clicks Refresh, selects the date, tour, and sets the ticket count
5. Adds to cart — **complete the purchase yourself in the browser window**

## Bugs

- selected tickets are for seniors 65+
