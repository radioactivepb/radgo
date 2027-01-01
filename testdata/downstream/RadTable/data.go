package main

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type sheet struct {
	name   string
	header []string
	rows   [][]string
	index  []string
}

func read(ctx context.Context, path string) (*sheet, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parse(ctx, path, f)
}

func parse(ctx context.Context, path string, in io.Reader) (*sheet, error) {
	r := csv.NewReader(in)
	if strings.EqualFold(filepath.Ext(path), ".tsv") {
		r.Comma = '\t'
	}
	s := &sheet{name: filepath.Base(path)}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		for _, v := range row {
			if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
				return nil, errors.New("Expected UTF-8 text")
			}
		}
		if s.header == nil {
			row[0] = strings.TrimPrefix(row[0], "\ufeff")
			s.header = row
			continue
		}
		s.add(row)
	}
	if s.header == nil {
		return nil, errors.New("No header row found")
	}
	return s, nil
}

func (s *sheet) add(row []string) {
	s.rows = append(s.rows, row)
	s.index = append(s.index, strings.ToLower(strings.Join(row, "\x00")))
}

func sample(n int) *sheet {
	s := &sheet{name: "Sample inventory", header: []string{"SKU", "Component", "Warehouse", "In stock", "Unit price", "Status"}}
	for i := range n {
		qty := i * 137 % 501
		state := "Available"
		if qty < 50 {
			state = "Low stock"
		}
		if qty == 0 {
			state = "Sold out"
		}
		s.add([]string{fmt.Sprintf("RT-%06d", i+1), []string{"Sensor", "Cable", "Adapter", "Relay", "Switch"}[i%5], []string{"London", "Oslo", "Tokyo", "Boston"}[i%4], strconv.Itoa(qty), fmt.Sprintf("%.2f", float64(99+i*73%25000)/100), state})
	}
	return s
}

// Keep the source immutable so a new search can supersede a running sort.
func (s *sheet) view(ctx context.Context, q string, col int, asc bool) []int {
	q = strings.ToLower(q)
	ids := make([]int, 0, len(s.rows))
	for i, key := range s.index {
		if i%1024 == 0 && ctx.Err() != nil {
			return nil
		}
		if strings.Contains(key, q) {
			ids = append(ids, i)
		}
	}
	if col < 0 {
		return ids
	}
	nums := make([]float64, len(s.rows))
	for _, i := range ids {
		v, err := strconv.ParseFloat(s.rows[i][col], 64)
		if err != nil || math.IsNaN(v) {
			nums = nil
			break
		}
		nums[i] = v
	}
	slices.SortStableFunc(ids, func(i, j int) int {
		if !asc {
			i, j = j, i
		}
		if nums != nil {
			if nums[i] < nums[j] {
				return -1
			}
			if nums[i] > nums[j] {
				return 1
			}
			return 0
		}
		return strings.Compare(s.rows[i][col], s.rows[j][col])
	})
	return ids
}
