package glance

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
)

var marketsWidgetTemplate = mustParseTemplate("markets.html", "widget-base.html")
var marketsWidgetExpandedTemplate = mustParseTemplate("markets-expanded.html")

type marketsWidget struct {
	widgetBase         `yaml:",inline"`
	Timeout            durationField   `yaml:"timeout"`
	StocksRequests     []marketRequest `yaml:"stocks"`
	MarketRequests     []marketRequest `yaml:"markets"`
	ChartLinkTemplate  string          `yaml:"chart-link-template" editor-semantic:"market-link-template"`
	SymbolLinkTemplate string          `yaml:"symbol-link-template" editor-semantic:"market-link-template"`
	Sort               string          `yaml:"sort-by"`
	Markets            marketList      `yaml:"-"`
}

func (widget *marketsWidget) initialize() error {
	widget.withTitle("Markets").withCacheDuration(time.Hour)

	// legacy support, remove in v0.10.0
	if len(widget.MarketRequests) == 0 {
		widget.MarketRequests = widget.StocksRequests
	}

	for i := range widget.MarketRequests {
		m := &widget.MarketRequests[i]

		if widget.ChartLinkTemplate != "" && m.ChartLink == "" {
			m.ChartLink = strings.ReplaceAll(widget.ChartLinkTemplate, "{SYMBOL}", m.Symbol)
		}

		if widget.SymbolLinkTemplate != "" && m.SymbolLink == "" {
			m.SymbolLink = strings.ReplaceAll(widget.SymbolLinkTemplate, "{SYMBOL}", m.Symbol)
		}
	}

	return nil
}

func (widget *marketsWidget) update(ctx context.Context) {
	ctx = withWidgetResourceFreshness(ctx, &widget.widgetBase)
	markets, err := fetchMarketsDataFromYahoo(ctx, widget.MarketRequests, widget.Timeout)

	if !widget.canContinueUpdateAfterHandlingErr(err) {
		return
	}

	if widget.Sort == "absolute-change" {
		markets.sortByAbsChange()
	} else if widget.Sort == "change" {
		markets.sortByChange()
	}

	widget.Markets = markets
}

func (widget *marketsWidget) Render() template.HTML {
	return widget.renderTemplate(widget, marketsWidgetTemplate)
}
func (widget *marketsWidget) RenderExpanded() template.HTML {
	return widget.renderTemplate(widget, marketsWidgetExpandedTemplate)
}

type marketRequest struct {
	CustomName string `yaml:"name"`
	Symbol     string `yaml:"symbol" editor-required:"true"`
	ChartLink  string `yaml:"chart-link" editor-semantic:"navigation-url"`
	SymbolLink string `yaml:"symbol-link" editor-semantic:"navigation-url"`
}

type market struct {
	marketRequest
	Name           string
	Currency       string
	CurrencySymbol string
	Price          float64
	PriceHint      int
	PercentChange  float64
	SvgChartPoints string
}

type marketList []market

func (t marketList) sortByAbsChange() {
	sort.Slice(t, func(i, j int) bool {
		return math.Abs(t[i].PercentChange) > math.Abs(t[j].PercentChange)
	})
}

func (t marketList) sortByChange() {
	sort.Slice(t, func(i, j int) bool {
		return t[i].PercentChange > t[j].PercentChange
	})
}

type marketResponseJson struct {
	Chart struct {
		Result []struct {
			Meta struct {
				Currency           string  `json:"currency"`
				Symbol             string  `json:"symbol"`
				RegularMarketPrice float64 `json:"regularMarketPrice"`
				PreviousClose      float64 `json:"previousClose"`
				ChartPreviousClose float64 `json:"chartPreviousClose"`
				ShortName          string  `json:"shortName"`
				PriceHint          int     `json:"priceHint"`
			} `json:"meta"`
			Indicators struct {
				Quote []struct {
					Close []float64 `json:"close,omitempty"`
				} `json:"quote"`
			} `json:"indicators"`
		} `json:"result"`
	} `json:"chart"`
}

const marketChartDays = 21

func fetchMarketsDataFromYahoo(ctx context.Context, marketRequests []marketRequest, timeouts ...durationField) (marketList, error) {
	for i := range marketRequests {
		_, err := http.NewRequestWithContext(
			ctx,
			http.MethodGet,
			fmt.Sprintf(
				"https://query1.finance.yahoo.com/v8/finance/chart/%s?range=1mo&interval=1d",
				marketRequests[i].Symbol,
			),
			nil,
		)
		if err != nil {
			return nil, contentFetchError(
				errNoContent,
				1,
				len(marketRequests),
				"markets",
				fmt.Errorf("creating market request: %w", err),
			)
		}
	}

	task := func(request marketRequest) (marketResponseJson, error) {
		return fetchYahooMarketResource(ctx, request.Symbol, timeouts...)
	}

	job := newJob(task, marketRequests).withContext(ctx)

	responses, errs, err := workerPoolDo(job)
	if err != nil {
		return nil, fmt.Errorf("%w: fetching market data: %w", errNoContent, err)
	}

	markets := make(marketList, 0, len(responses))
	failed := 0
	var firstFailure error

	for i := range responses {
		if errs[i] != nil {
			failed++

			if firstFailure == nil {
				firstFailure = errs[i]
			}

			continue
		}

		response := responses[i]

		if len(response.Chart.Result) == 0 {
			failed++

			if firstFailure == nil {
				firstFailure = errors.New("market response contains no data")
			}

			continue
		}

		result := &response.Chart.Result[0]
		// A successful JSON decode does not guarantee a quote series exists.
		// Treat this symbol as failed while retaining other usable symbols.
		if len(result.Indicators.Quote) == 0 {
			failed++
			if firstFailure == nil {
				firstFailure = errors.New("market response contains no quote series")
			}
			continue
		}
		prices := result.Indicators.Quote[0].Close

		if len(prices) > marketChartDays {
			prices = prices[len(prices)-marketChartDays:]
		}

		previous := marketPreviousClose(
			result.Meta.RegularMarketPrice,
			result.Meta.PreviousClose,
			prices,
		)

		points := svgPolylineCoordsFromYValues(100, 50, maybeCopySliceWithoutZeroValues(prices))

		markets = append(markets, market{
			marketRequest:  marketRequests[i],
			Price:          result.Meta.RegularMarketPrice,
			CurrencySymbol: currencyToSymbol[result.Meta.Currency],
			Currency:       result.Meta.Currency,
			PriceHint:      result.Meta.PriceHint,
			Name: ternary(marketRequests[i].CustomName == "",
				result.Meta.ShortName,
				marketRequests[i].CustomName,
			),
			PercentChange: percentChange(
				result.Meta.RegularMarketPrice,
				previous,
			),
			SvgChartPoints: points,
		})
	}

	if len(markets) == 0 {
		return nil, contentFetchError(
			errNoContent,
			failed,
			len(marketRequests),
			"markets",
			firstFailure,
		)
	}

	if failed > 0 {
		return markets, contentFetchError(
			errPartialContent,
			failed,
			len(marketRequests),
			"markets",
			firstFailure,
		)
	}

	return markets, nil
}

func marketPreviousClose(current, previousClose float64, prices []float64) float64 {
	if previousClose != 0 {
		return previousClose
	}

	for i := len(prices) - 2; i >= 0; i-- {
		if prices[i] != 0 {
			return prices[i]
		}
	}

	return current
}

var currencyToSymbol = map[string]string{
	"USD": "$",
	"EUR": "€",
	"JPY": "¥",
	"CAD": "C$",
	"AUD": "A$",
	"GBP": "£",
	"CHF": "Fr",
	"NZD": "N$",
	"INR": "₹",
	"BRL": "R$",
	"RUB": "₽",
	"TRY": "₺",
	"ZAR": "R",
	"CNY": "¥",
	"KRW": "₩",
	"HKD": "HK$",
	"SGD": "S$",
	"SEK": "kr",
	"NOK": "kr",
	"DKK": "kr",
	"PLN": "zł",
	"PHP": "₱",
}

func (widget *marketsWidget) MicroItems(open bool) []statusBarCompactItem {
	return marketsStatusBarCompactItems(widget, open)
}

func (widget *marketsWidget) setDefaultTimeout(value durationField) {
	widget.Timeout = value
}
