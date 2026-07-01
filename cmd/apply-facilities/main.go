package main

import (
	"fmt"
	"log"
	"path"

	"github.com/algebananazzzzz/planear/pkg/core/apply"
	planearTypes "github.com/algebananazzzzz/planear/pkg/types"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/config"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/constants"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/db"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/formatters"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
)

func main() {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatalf("Failed to configure: %v", err)
	}

	dbClient, err := db.LoadDBClient(cfg.PostgresDSN)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}

	outputFilePath := path.Join(cfg.DataDir, "generated", fmt.Sprintf(constants.FacilitiesPlanFilename, cfg.Env))

	params := apply.RunParams[types.FacilityRecord]{
		PlanFilePath: outputFilePath,
		FormatRecord: formatters.FormatFacilityRecord,
		FormatKey:    formatters.FormatFacilityKey,
		OnAdd: func(r planearTypes.RecordAddition[types.FacilityRecord]) error {
			return db.UpsertFacility(dbClient, r.New)
		},
		OnUpdate: func(r planearTypes.RecordUpdate[types.FacilityRecord]) error {
			return db.UpsertFacility(dbClient, r.New)
		},
		OnDelete: func(r planearTypes.RecordDeletion[types.FacilityRecord]) error {
			return db.DeactivateFacility(dbClient, r.Old.Venue, r.Old.SubVenue)
		},
	}

	if err := apply.Run(params); err != nil {
		log.Fatalf("failed to apply plan: %v", err)
	}
}
