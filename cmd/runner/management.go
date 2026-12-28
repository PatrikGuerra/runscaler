package main

import (
	"log/slog"

	"github.com/ysya/runscaler/internal/config"
	"github.com/ysya/runscaler/internal/health"
	"github.com/ysya/runscaler/internal/management"
)

func publicManagementConfig(cfg config.Config, runtimes []*scaleSetRuntime, limit int) management.Config {
	public := management.Config{
		Concurrent:   limit,
		DrainTimeout: cfg.EffectiveDrainTimeout().String(),
		LogLevel:     cfg.LogLevel,
		DiskGuard:    cfg.IsDiskGuardEnabled(),
		ScaleSets:    make([]management.ScaleSet, 0, len(runtimes)),
	}
	for _, rt := range runtimes {
		ss := rt.config
		retry := ss.EffectiveRetry()
		group := management.ScaleSet{
			Name:       ss.ScaleSetName,
			Provider:   ss.Provider,
			MinRunners: ss.MinRunners.ConfigValue(),
			MaxRunners: rt.maxRunners,
			Retry: management.RetrySettings{
				Initial:       retry.Initial.String(),
				Max:           retry.Max.String(),
				CooldownAfter: retry.CooldownAfter,
				Cooldown:      retry.Cooldown.String(),
			},
		}
		if !ss.IsTart() {
			group.Docker = &management.DockerLimits{
				MemoryMB:  ss.Docker.Memory,
				CPU:       ss.Docker.CPU,
				PidsLimit: ss.Docker.PidsLimit,
			}
		}
		public.ScaleSets = append(public.ScaleSets, group)
	}
	return public
}

func startManagementAPI(path string, public management.Config, server *health.HealthServer, logger *slog.Logger) (func(), error) {
	handler, err := management.NewHandler(public, server.Snapshot)
	if err != nil {
		return nil, err
	}
	return management.Start(path, handler, logger)
}
