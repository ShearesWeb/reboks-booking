package main

import (
	"fmt"
	"log"
	"path"

	"github.com/algebananazzzzz/planear/pkg/core/plan"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/config"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/constants"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/db"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/formatters"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/validators"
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

	params := plan.GenerateParams[types.FacilityRecord]{
		CSVPath:        cfg.DataDir,
		OutputFilePath: outputFilePath,
		ExtractKeyFunc: formatters.ExtractFacilityKey,
		LoadRemoteRecords: func() (map[string]types.FacilityRecord, error) {
			return db.GetAllFacilities(dbClient)
		},
		FormatRecordFunc: formatters.FormatFacilityRecord,
		FormatKeyFunc:    formatters.FormatFacilityKey,
		ValidateRecord:   validators.ValidateFacility,
	}

	if _, err := plan.Generate(params); err != nil {
		log.Fatalf("failed to generate plan: %v", err)
	}
}
