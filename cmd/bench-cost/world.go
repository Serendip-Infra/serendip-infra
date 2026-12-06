package main

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// The world's shape: 5 × 5 × 2 = 50 Deployments.
const (
	worldProjects   = 5
	worldComponents = 5
)

// deployment is one seeded Deployment and the IDs a record or a usage
// key needs.
type deployment struct {
	ID, Component, Environment, Application, Project string
	// Index is its place in the world, 0–49.
	Index int
	// Prod is true in the prod Environment.
	Prod bool
}

// world is what seed wrote.
type world struct {
	Deployments []deployment
	// Projects and Applications are by Project, in order.
	Projects, Applications []string
}

// seed writes the world's resources through the resource stores, so the
// graph edges the API reads are written as for any resource. Names start
// with "bench-" so a store copy's own resources don't clash.
func seed(ctx context.Context, db *sql.DB) (world, error) {
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject)
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment)
	apps := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication)
	comps := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent)
	deps := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment)
	owned := func(kind resource.Kind, id string) []resource.OwnerRef {
		return []resource.OwnerRef{{Kind: kind, ID: id}}
	}

	var w world
	for p := range worldProjects {
		proj, err := projects.Create(ctx, resource.Project{Metadata: resource.Metadata{Name: fmt.Sprintf("bench-p%d", p+1)}})
		if err != nil {
			return w, fmt.Errorf("create Project: %w", err)
		}
		var envIDs [2]string
		for i, name := range []string{"dev", "prod"} {
			e, err := envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{
				Name: fmt.Sprintf("bench-p%d-%s", p+1, name), OwnerRefs: owned(resource.KindProject, proj.Metadata.ID)}})
			if err != nil {
				return w, fmt.Errorf("create Environment: %w", err)
			}
			envIDs[i] = e.Metadata.ID
		}
		proj.Spec.Pipeline = resource.Pipeline{Paths: []resource.PromotionPath{{From: envIDs[0], To: []string{envIDs[1]}}}}
		if proj, err = projects.Update(ctx, proj); err != nil {
			return w, fmt.Errorf("set the pipeline: %w", err)
		}
		app, err := apps.Create(ctx, resource.Application{Metadata: resource.Metadata{
			Name: fmt.Sprintf("bench-p%d-app", p+1), OwnerRefs: owned(resource.KindProject, proj.Metadata.ID)}})
		if err != nil {
			return w, fmt.Errorf("create Application: %w", err)
		}
		w.Projects = append(w.Projects, proj.Metadata.ID)
		w.Applications = append(w.Applications, app.Metadata.ID)
		for c := range worldComponents {
			comp, err := comps.Create(ctx, resource.Component{
				Metadata: resource.Metadata{Name: fmt.Sprintf("bench-p%d-c%d", p+1, c+1), OwnerRefs: owned(resource.KindApplication, app.Metadata.ID)},
				Spec:     resource.ComponentSpec{Image: "registry.local/bench:1"}})
			if err != nil {
				return w, fmt.Errorf("create Component: %w", err)
			}
			for i, env := range envIDs {
				d, err := deps.Create(ctx, resource.Deployment{
					Metadata: resource.Metadata{Name: fmt.Sprintf("bench-p%d-c%d-%d", p+1, c+1, i), OwnerRefs: owned(resource.KindEnvironment, env)},
					Spec:     resource.DeploymentSpec{Component: comp.Metadata.ID}})
				if err != nil {
					return w, fmt.Errorf("create Deployment: %w", err)
				}
				w.Deployments = append(w.Deployments, deployment{ID: d.Metadata.ID, Component: comp.Metadata.ID, Environment: env,
					Application: app.Metadata.ID, Project: proj.Metadata.ID, Index: len(w.Deployments), Prod: i == 1})
			}
		}
	}
	return w, nil
}
