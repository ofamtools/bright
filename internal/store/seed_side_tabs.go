package store

import (
	"context"
	"time"

	"bright/internal/domain"
)

// KeepChosen keeps what the owner chose with a key instead of the value of a setting.
func (s *Store) KeepChosen(ctx context.Context, id, chosen string) error {
	ref := domain.Ref{Kind: "setting", ID: id}
	rec, err := s.Get(ctx, ref)
	if err != nil {
		return s.NotSaved(ctx, ref, err)
	}
	_, err = s.Patch(ctx, rec.Ref(), map[string]any{
		"chosen": rec.StringProp("value") + ">" + chosen, "updatedAt": rec.UpdatedAt.Format(time.RFC3339Nano),
	})
	return err
}

func sideTabSettings() map[string]map[string]any {
	states := []string{domain.SideTabsOpen, domain.SideTabsFolded, domain.SideTabsHidden}
	state := func(title, first, window string) map[string]any {
		return map[string]any{
			"title": "Tabs at the Side: " + title, "value": first, "valueType": "enum", "category": "ui", "options": states,
			"description": "How the list of pages is in " + window + ". Bright keeps here what you last chose with g |, and a new window starts with it. Other open windows stay as they are.",
		}
	}
	return map[string]map[string]any{
		domain.TabsPlaceSetting: {
			"title": "Place of the Tabs", "value": domain.TabsAtSide, "valueType": "enum", "category": "ui",
			"options":     []string{domain.TabsAtSide, domain.TabsAtTop},
			"description": "side: the pages are a list at the left (g \\ goes into it, g | folds it). top: they are tabs in the top bar.",
		},
		domain.ZoomCoversSetting: {
			"title": "Zoom Covers", "value": domain.ZoomCoversPage, "valueType": "enum", "category": "ui",
			"options":     []string{domain.ZoomCoversPage, domain.ZoomCoversWindow},
			"description": "What a zoomed pane, card or prototype covers. page: the room of the page, and the list of pages stays. window: the list goes away too.",
		},
		domain.SideTabsOpenSetting: {
			"title": "Tabs at the Side: Wide Window From", "value": 150, "valueType": "int", "category": "ui",
			"description": "From this many columns on a window counts as wide.",
		},
		domain.SideTabsFoldSetting: {
			"title": "Tabs at the Side: Middle Window From", "value": 100, "valueType": "int", "category": "ui",
			"description": "From this many columns on a window counts as middle, below it as small.",
		},
		domain.SideTabsWidthSetting: {
			"title": "Tabs at the Side: Width", "value": 22, "valueType": "int", "category": "ui",
			"description": "Columns of the open list, 16 to 40. You can also drag its edge.",
		},
		domain.SideTabsWideSetting:   state("Wide Window", domain.SideTabsOpen, "a wide window"),
		domain.SideTabsMiddleSetting: state("Middle Window", domain.SideTabsFolded, "a middle window"),
		domain.SideTabsSmallSetting:  state("Small Window", domain.SideTabsHidden, "a small window. Hidden: g \\ opens it over the page"),
	}
}
