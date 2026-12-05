package buildings

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
)

//go:embed buildings.json
var seedBytes []byte

const (
	ProbeRadiusM     = 3000.0
	ProbeRadiusRatio = 0.05
	LocateAttempts   = 3
	VerifyMaxM       = 50.0
	earthRadiusM     = 6371000.0
	degLatM          = earthRadiusM * math.Pi / 180.0
)

var (
	defaultBase   = Point{112.936833, 28.157238}
	probeBearings = []float64{0, 120, 240}
)

type Point struct {
	Lon float64
	Lat float64
}

type Checker interface {
	CheckLocation(jd, wd float64, dklb string) (map[string]any, error)
}

type seedData struct {
	Base   []float64            `json:"base"`
	Points map[string][]float64 `json:"points"`
}

var parsedSeed = func() seedData {
	var s seedData
	_ = json.Unmarshal(seedBytes, &s)
	return s
}()

func Base() Point {
	if len(parsedSeed.Base) == 2 {
		return Point{parsedSeed.Base[0], parsedSeed.Base[1]}
	}
	return defaultBase
}

func Resolve(schoolName string) (Point, bool) {
	name := strings.TrimSpace(schoolName)
	if name == "" {
		return Point{}, false
	}
	coords, ok := parsedSeed.Points[name]
	if !ok || len(coords) != 2 {
		return Point{}, false
	}
	return Point{coords[0], coords[1]}, true
}

func degLonM(lat float64) float64 {
	return degLatM * math.Cos(lat*math.Pi/180.0)
}

func Shift(p Point, east, north float64) Point {
	return Point{
		Lon: p.Lon + east/degLonM(p.Lat),
		Lat: p.Lat + north/degLatM,
	}
}

func Scatter(p Point, radiusM float64) Point {
	if radiusM <= 0 {
		return p
	}
	d := radiusM * math.Sqrt(rand.Float64())
	bearing := rand.Float64() * 2 * math.Pi
	return Shift(p, d*math.Sin(bearing), d*math.Cos(bearing))
}

func Distance(a, b Point) float64 {
	lat1 := a.Lat * math.Pi / 180.0
	lat2 := b.Lat * math.Pi / 180.0
	dLat := (b.Lat - a.Lat) * math.Pi / 180.0
	dLon := (b.Lon - a.Lon) * math.Pi / 180.0
	h := math.Pow(math.Sin(dLat/2), 2) + math.Cos(lat1)*math.Cos(lat2)*math.Pow(math.Sin(dLon/2), 2)
	if h > 1.0 {
		h = 1.0
	}
	return 2 * earthRadiusM * math.Asin(math.Sqrt(h))
}

func Verdict(client Checker, p Point, dklb string) (map[string]any, error) {
	body, err := client.CheckLocation(p.Lon, p.Lat, dklb)
	if err != nil {
		return nil, err
	}
	if fmt.Sprint(body["code"]) != "200" {
		return nil, errors.New("学校接口没有返回定位判定，请稍后重试")
	}
	data, ok := body["data"].(map[string]any)
	if !ok || data == nil {
		return nil, errors.New("学校接口没有返回定位判定，请稍后重试")
	}
	if _, exists := data["fwMi"]; !exists {
		data["fwMi"] = 300.0
	}
	return data, nil
}

func Check(client Checker, p Point, dklb string) (map[string]any, error) {
	data, err := Verdict(client, p, dklb)
	if err != nil {
		return nil, err
	}
	if data["pcMi"] == nil {
		return nil, errors.New("学校接口没有返回定位距离，请稍后重试")
	}
	return data, nil
}

func ecef(p Point) [3]float64 {
	lat := p.Lat * math.Pi / 180.0
	lon := p.Lon * math.Pi / 180.0
	return [3]float64{
		earthRadiusM * math.Cos(lat) * math.Cos(lon),
		earthRadiusM * math.Cos(lat) * math.Sin(lon),
		earthRadiusM * math.Sin(lat),
	}
}

func geo(v [3]float64) Point {
	return Point{
		Lon: math.Atan2(v[1], v[0]) * 180.0 / math.Pi,
		Lat: math.Atan2(v[2], math.Hypot(v[0], v[1])) * 180.0 / math.Pi,
	}
}

func dot(a, b [3]float64) float64 {
	return a[0]*b[0] + a[1]*b[1] + a[2]*b[2]
}

func Solve(points []Point, dists []float64) (Point, error) {
	var p [3][3]float64
	var chord [3]float64
	for i := range 3 {
		p[i] = ecef(points[i])
		chord[i] = 2 * earthRadiusM * math.Sin(dists[i]/(2*earthRadiusM))
	}
	var n1, n2 [3]float64
	for k := range 3 {
		n1[k] = 2 * (p[1][k] - p[0][k])
		n2[k] = 2 * (p[2][k] - p[0][k])
	}
	k1 := dot(p[1], p[1]) - dot(p[0], p[0]) + chord[0]*chord[0] - chord[1]*chord[1]
	k2 := dot(p[2], p[2]) - dot(p[0], p[0]) + chord[0]*chord[0] - chord[2]*chord[2]

	n1n1 := dot(n1, n1)
	n2n2 := dot(n2, n2)
	n1n2 := dot(n1, n2)
	det := n1n1*n2n2 - n1n2*n1n2
	if det <= 1e-6*n1n1*n2n2 {
		return Point{}, errors.New("三个探点重合，无法测定坐标")
	}

	along := [3]float64{
		n1[1]*n2[2] - n1[2]*n2[1],
		n1[2]*n2[0] - n1[0]*n2[2],
		n1[0]*n2[1] - n1[1]*n2[0],
	}
	a := (k1*n2n2 - k2*n1n2) / det
	b := (k2*n1n1 - k1*n1n2) / det
	anchor := [3]float64{
		a*n1[0] + b*n2[0],
		a*n1[1] + b*n2[1],
		a*n1[2] + b*n2[2],
	}

	qa := dot(along, along)
	qb := 2 * dot(anchor, along)
	qc := dot(anchor, anchor) - earthRadiusM*earthRadiusM
	disc := qb*qb - 4*qa*qc

	var roots []float64
	if disc <= 0 {
		roots = []float64{-qb / (2 * qa)}
	} else {
		r := math.Sqrt(disc)
		roots = []float64{(-qb + r) / (2 * qa), (-qb - r) / (2 * qa)}
	}

	var best Point
	bestErr := math.Inf(1)
	for _, t := range roots {
		cand := geo([3]float64{
			anchor[0] + t*along[0],
			anchor[1] + t*along[1],
			anchor[2] + t*along[2],
		})
		maxErr := 0.0
		for i := range 3 {
			if e := math.Abs(Distance(cand, points[i]) - dists[i]); e > maxErr {
				maxErr = e
			}
		}
		if maxErr < bestErr {
			bestErr = maxErr
			best = cand
		}
	}
	return best, nil
}

func Locate(client Checker, start Point, dklb string) (Point, string, error) {
	basePoint := start
	current := ProbeRadiusM
	for range LocateAttempts {
		points := make([]Point, 0, 3)
		dists := make([]float64, 0, 3)
		for _, bearing := range probeBearings {
			angle := bearing * math.Pi / 180.0
			pt := Shift(basePoint, current*math.Sin(angle), current*math.Cos(angle))
			data, err := Check(client, pt, dklb)
			if err != nil {
				return Point{}, "", err
			}
			d, _ := data["pcMi"].(float64)
			dists = append(dists, d)
			points = append(points, pt)
		}
		guess, err := Solve(points, dists)
		if err != nil {
			return Point{}, "", err
		}
		verified, err := Check(client, guess, dklb)
		if err != nil {
			return Point{}, "", err
		}
		if d, _ := verified["pcMi"].(float64); d <= VerifyMaxM {
			name, _ := verified["yxMc"].(string)
			return guess, name, nil
		}
		minDist := dists[0]
		for _, d := range dists[1:] {
			if d < minDist {
				minDist = d
			}
		}
		basePoint = guess
		current = math.Max(ProbeRadiusM, ProbeRadiusRatio*minDist)
	}
	return Point{}, "", errors.New("未能测定打卡位置，请稍后重试")
}

func ForStudent(client Checker, name, dklb string) (Point, string, map[string]any, string, error) {
	schoolName := strings.TrimSpace(name)
	hasName := schoolName != ""
	if hasName {
		if cached, ok := Resolve(schoolName); ok {
			found, err := Verdict(client, cached, dklb)
			if err != nil {
				return Point{}, "", nil, "", err
			}
			if canDk, _ := found["canDk"].(bool); canDk {
				return cached, schoolName, found, "cache", nil
			}
		}
	}

	probe, err := Verdict(client, Base(), dklb)
	if err != nil {
		return Point{}, "", nil, "", err
	}
	if !hasName {
		if yxMc, _ := probe["yxMc"].(string); yxMc != "" {
			schoolName = yxMc
		}
	}
	if canDk, _ := probe["canDk"].(bool); canDk && probe["pcMi"] == nil {
		return Base(), schoolName, probe, "base_accepted", nil
	}
	if !hasName {
		if cached, ok := Resolve(schoolName); ok {
			found, err := Verdict(client, cached, dklb)
			if err != nil {
				return Point{}, "", nil, "", err
			}
			if canDk, _ := found["canDk"].(bool); canDk {
				return cached, schoolName, found, "cache", nil
			}
		}
	}

	coord, measured, err := Locate(client, Base(), dklb)
	if err != nil {
		return Point{}, "", nil, "", err
	}
	if measured == "" {
		measured = schoolName
	}
	verified, err := Check(client, coord, dklb)
	if err != nil {
		return Point{}, "", nil, "", err
	}
	return coord, measured, verified, "located", nil
}
