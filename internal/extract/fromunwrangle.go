package extract

import (
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"go-wordpress/internal/fetch"
	"go-wordpress/internal/normalize"
)

func finishUnwrangle(resp *Response, data *fetch.UnwrangleProduct, target *url.URL) *Response {
	product := &Product{
		Title: strings.TrimSpace(data.Name),
		URL:   target.String(),
		Price: Price{State: PriceUnknown},
	}
	if doc, err := goquery.NewDocumentFromReader(strings.NewReader(data.Description)); err == nil {
		if description := normalize.Text(nodesText(doc.Find("body"), false)); description != "" {
			product.Description = &description
		}
	}

	offer := data.UnwrangleOffer
	offer.InStock = data.HasInStockVariants
	if data.PriceRange.HasRange {
		offer.Price = data.PriceRange.Min
	}
	if uids, hasUID := target.Query()["uid"]; hasUID {
		// A variant request can use only the requested finish's offer.
		offer = fetch.UnwrangleOffer{}
		if len(uids) == 1 {
			if uid, err := strconv.ParseInt(uids[0], 10, 64); err == nil && uid > 0 {
				for _, variant := range data.Variants {
					if variant.ID == uid {
						offer = variant.UnwrangleOffer
						break
					}
				}
			}
		}
	}
	currency := strings.ToUpper(strings.TrimSpace(offer.Currency))
	if currency == CurrencyUSD {
		if product.Price.Current = structuredAmount(offer.Price, currency); product.Price.Current != nil {
			product.Price.Currency = currency
		}
	}
	if offer.InStock != nil {
		product.Price.State = PriceOutOfStock
		if *offer.InStock {
			product.Price.State = PriceAvailable
		}
	}
	for _, raw := range offer.Images {
		raw = strings.TrimSpace(raw)
		image, err := url.Parse(raw)
		if err == nil && image.Hostname() != "" && image.User == nil && (image.Scheme == "http" || image.Scheme == "https") {
			product.ImageURL = &raw
			break
		}
	}
	for _, group := range data.FeatureGroups {
		for _, spec := range group.Features {
			if value := unwrangleSpecValue(spec); value != "" && strings.TrimSpace(spec.Name) != "" {
				product.Specs = append(product.Specs, Spec{Group: strings.TrimSpace(group.Name), Name: strings.TrimSpace(spec.Name), Value: value})
			}
		}
	}
	if len(product.Specs) == 0 {
		keys := make([]string, 0, len(data.Specifications))
		for key := range data.Specifications {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if value := unwrangleSpecValue(data.Specifications[key]); value != "" && strings.TrimSpace(key) != "" {
				product.Specs = append(product.Specs, Spec{Name: strings.ReplaceAll(strings.TrimSpace(key), "_", " "), Value: value})
			}
		}
	}
	return finishStructuredProduct(resp, product, ReasonNotInUnwrangleResponse)
}

func unwrangleSpecValue(spec fetch.UnwrangleSpec) string {
	var value string
	if len(spec.Value) == 0 || json.Unmarshal(spec.Value, &value) == nil {
		value = strings.TrimSpace(value)
	} else if err := json.Unmarshal(spec.Value, new(json.Number)); err == nil || string(spec.Value) == "true" || string(spec.Value) == "false" {
		value = string(spec.Value)
	}
	if value != "" {
		value = strings.TrimSpace(value + " " + strings.TrimSpace(spec.Units))
	}
	return value
}

func unwrangleEvidenceURL(raw string) string {
	target, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	target.RawQuery, target.ForceQuery = "", false
	return target.String()
}
