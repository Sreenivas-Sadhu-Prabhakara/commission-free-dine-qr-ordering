package shop

import (
	"fmt"
	"sort"
	"strings"
)

// Filter is what the customer ticks on the menu.
type Filter struct {
	// Diet is the least strict mark the customer will eat: "veg" shows vegan
	// and vegetarian items, "egg" adds egg dishes, "" shows everything.
	Diet Diet `json:"diet"`
	// Avoid lists allergens the customer must not have. With any entry here
	// an item is shown only if the owner has reviewed its allergens and none
	// of them is on the list — an unreviewed item is hidden, because "we never
	// checked" is not "it is free of it".
	Avoid []string `json:"avoid"`
}

// MenuItem is an item as the customer sees it.
type MenuItem struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	PriceMinor        int64    `json:"priceMinor"`
	Price             string   `json:"price"`
	Diet              Diet     `json:"diet"`
	Allergens         []string `json:"allergens"`
	AllergensReviewed bool     `json:"allergensReviewed"`
}

// Section is one category of the menu, in the order the owner first used it.
type Section struct {
	Category string     `json:"category"`
	Items    []MenuItem `json:"items"`
}

// MenuView is the filtered menu plus how many items the filter hid.
type MenuView struct {
	Sections []Section `json:"sections"`
	Shown    int       `json:"shown"`
	Hidden   int       `json:"hidden"`
}

// Matches reports whether an item passes the filter.
func (f Filter) Matches(it Item) bool {
	if f.Diet != "" && it.Diet.rank() > f.Diet.rank() {
		return false
	}
	if len(f.Avoid) == 0 {
		return true
	}
	if !it.AllergensReviewed {
		return false
	}
	for _, a := range it.Allergens {
		for _, avoid := range f.Avoid {
			if strings.EqualFold(a, strings.TrimSpace(avoid)) {
				return false
			}
		}
	}
	return true
}

// Validate refuses a filter that names something the shop does not know, so a
// misspelled allergen cannot silently filter nothing.
func (f Filter) Validate(s *Shop) error {
	if f.Diet != "" && f.Diet.rank() < 0 {
		return fmt.Errorf("diet %q is not vegan, veg, egg or nonveg", f.Diet)
	}
	for _, a := range f.Avoid {
		found := false
		for _, known := range s.Settings.Allergens {
			if strings.EqualFold(known, strings.TrimSpace(a)) {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("%q is not an allergen this menu is marked for", a)
		}
	}
	return nil
}

// Menu returns the available items that pass the filter, grouped by category.
func (s *Shop) Menu(f Filter) MenuView {
	view := MenuView{Sections: []Section{}}
	index := map[string]int{}
	for _, it := range s.Items {
		if !it.Available {
			continue
		}
		if !f.Matches(it) {
			view.Hidden++
			continue
		}
		i, ok := index[it.Category]
		if !ok {
			i = len(view.Sections)
			index[it.Category] = i
			view.Sections = append(view.Sections, Section{Category: it.Category})
		}
		allergens := append([]string{}, it.Allergens...)
		sort.Strings(allergens)
		view.Sections[i].Items = append(view.Sections[i].Items, MenuItem{
			ID: it.ID, Name: it.Name, Description: it.Description,
			PriceMinor: it.PriceMinor, Price: Format(it.PriceMinor, s.Settings.Market),
			Diet: it.Diet, Allergens: allergens, AllergensReviewed: it.AllergensReviewed,
		})
		view.Shown++
	}
	return view
}
