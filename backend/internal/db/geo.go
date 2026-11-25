package db

import (
	"database/sql"
	"strings"
	"time"
)

// IPGeoRecord stores a cached IP-to-coordinates lookup result.
type IPGeoRecord struct {
	IP          string  `json:"ip"`
	Country     string  `json:"country"`
	CountryCode string  `json:"countryCode"`
	City        string  `json:"city"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	ISP         string  `json:"isp,omitempty"`
	IsPrivate   bool    `json:"isPrivate"`
	UpdatedAt   string  `json:"updatedAt,omitempty"`
}

// GetIPGeoCache returns a cached geolocation entry for an IP address if present.
func (r *Repo) GetIPGeoCache(ip string) (*IPGeoRecord, error) {
	if r == nil || r.db == nil {
		return nil, nil
	}
	normalized := strings.TrimSpace(ip)
	if normalized == "" {
		return nil, nil
	}
	var rec IPGeoRecord
	var isPrivate int
	err := r.db.QueryRow(
		`SELECT ip, COALESCE(country, ''), COALESCE(countryCode, ''), COALESCE(city, ''), lat, lon, COALESCE(isp, ''), isPrivate, updatedAt
		 FROM ipGeoCache WHERE ip = ?`,
		normalized,
	).Scan(&rec.IP, &rec.Country, &rec.CountryCode, &rec.City, &rec.Lat, &rec.Lon, &rec.ISP, &isPrivate, &rec.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.IsPrivate = isPrivate != 0
	return &rec, nil
}

// UpsertIPGeoCache saves or refreshes a cached geolocation entry for an IP address.
func (r *Repo) UpsertIPGeoCache(rec *IPGeoRecord) error {
	if r == nil || r.db == nil || rec == nil {
		return nil
	}
	ip := strings.TrimSpace(rec.IP)
	if ip == "" {
		return nil
	}
	updatedAt := strings.TrimSpace(rec.UpdatedAt)
	if updatedAt == "" {
		updatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	isPrivate := 0
	if rec.IsPrivate {
		isPrivate = 1
	}
	_, err := r.db.Exec(
		`INSERT INTO ipGeoCache (ip, country, countryCode, city, lat, lon, isp, isPrivate, updatedAt)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(ip) DO UPDATE SET
			country = excluded.country,
			countryCode = excluded.countryCode,
			city = excluded.city,
			lat = excluded.lat,
			lon = excluded.lon,
			isp = excluded.isp,
			isPrivate = excluded.isPrivate,
			updatedAt = excluded.updatedAt`,
		ip, rec.Country, rec.CountryCode, rec.City, rec.Lat, rec.Lon, rec.ISP, isPrivate, updatedAt,
	)
	return err
}
