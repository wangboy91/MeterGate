package main

type Feature struct {
	FallbackLanes []string
	Affinity      map[string]int
	Epoch         map[string]int64
	Daily         int64
	Name          string
	Disabled      bool
	Limit         int
	Lane          string
	Routes        map[string][]string
}
type App struct {
	KeyEnv           string
	Daily, UserDaily int64
	Limit, UserLimit int
	Features         map[string]Feature
	Name             string
	Disabled         bool
	Grants           []string
	Keys             map[string]AccessKey
	LogPolicy        LogPolicy
	LogRules         []LogRule
	AssetHosts       []string
	NativeSuppliers  []string
}
type Provider struct {
	CacheRead, CacheWrite                *int64
	CacheHint                            string
	URL, KeyEnv, Model, Lane, Kind       string
	Cap, Input, Output                   int64
	Voices                               map[string]string
	Name, Supplier, Protocol, Path       string
	Disabled                             bool
	QueryPath, ResourceID                string
	CostUnit                             string
	Sizes, Resolutions, Aspects, Formats []string
	Durations                            []int64
	MaxCount                             int64
	ReferenceImages, AudioControl        bool
	secret                               string
}
type Config struct {
	Apps      map[string]App
	Providers map[string]Provider
	Suppliers map[string]Supplier
	Aliases   map[string]Alias
}
