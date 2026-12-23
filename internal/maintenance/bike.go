package maintenance

import (
	"errors"
	"time"
)

// Bike is a bike, or something listed as one, such as an indoor trainer. Only
// the name is needed; the other details are empty or zero while unknown.
type Bike struct {
	Name     string
	Retired  bool
	Kind     string // such as road, gravel or trainer
	Brand    string
	Model    string
	Year     int // model year
	Size     string
	WeightKg float64
	BoughtOn *time.Time
	Price    *float64
	Seller   string
	Notes    string
}

// Validate reports whether the details make sense.
func (b Bike) Validate() error {
	if b.Name == "" {
		return errors.New("bike name is required")
	}
	if b.Year != 0 && (b.Year < 1850 || b.Year > 2200) {
		return errors.New("the year needs four digits, such as 2024")
	}
	if !(b.WeightKg >= 0 && b.WeightKg < 200) { // also catches NaN, and grams given as kg
		return errors.New("the weight must be in kg, between 0 and 200")
	}
	if b.Price != nil && !(*b.Price >= 0) {
		return errors.New("the price cannot be negative")
	}
	return nil
}
