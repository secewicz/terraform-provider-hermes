package profile

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
)

func resourceSchema(_ context.Context, _ resource.SchemaRequest) schema.Schema {
	return schema.Schema{
		Description:         "Manages a named Hermes profile through the dashboard REST API.",
		MarkdownDescription: "Manages a named Hermes profile through the dashboard REST API. The `default` profile is protected and cannot be managed by this resource.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true,
			},
			"name": schema.StringAttribute{
				Required:            true,
				Description:         "Lowercase Hermes profile name. The default profile is protected.",
				MarkdownDescription: "Lowercase Hermes profile name. The `default` profile is protected.",
			},
			"description": schema.StringAttribute{
				Optional:            true,
				Description:         "Human-readable profile description.",
				MarkdownDescription: "Human-readable profile description.",
			},
			"clone_from": schema.StringAttribute{
				Optional:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:         "Optional existing profile to clone during creation.",
				MarkdownDescription: "Optional existing profile to clone during creation. Changing this requires replacement.",
			},
			"clone_all": schema.BoolAttribute{
				Optional:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
				Description:         "Clone the source profile's complete state during creation.",
				MarkdownDescription: "Clone the source profile's complete state during creation. Changing this requires replacement.",
			},
			"no_skills": schema.BoolAttribute{
				Optional:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
				Description:         "Skip bundled skill seeding during creation.",
				MarkdownDescription: "Skip bundled skill seeding during creation. Changing this requires replacement.",
			},
			"mirror_credentials": schema.BoolAttribute{
				Optional:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
				Description:         "Copy the launch profile's provider and tool keys, voice settings and model into the new profile during creation. Hermes defaults to true when omitted.",
				MarkdownDescription: "Copy the launch profile's provider and tool keys, voice settings and model into the new profile during creation (bot tokens and allowlists are stripped). Hermes defaults to `true` when omitted; `false` copies no keys, logins or model, and the root profile's logins stay readable through Hermes' fallback. Applies only at creation, so changing it requires replacement; Hermes does not report it back.",
			},
			"share_auth": schema.BoolAttribute{
				Optional:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
				Description:         "Let the new profile read the root profile's auth.json instead of getting its own copy. Hermes defaults to true when omitted.",
				MarkdownDescription: "Let the new profile read the root profile's `auth.json` instead of getting its own copy. Hermes defaults to `true` when omitted; `false` copies the logins once and drops single-use OAuth grants. Only has an effect together with `mirror_credentials`. Applies only at creation, so changing it requires replacement; Hermes does not report it back.",
			},
			"is_default": schema.BoolAttribute{
				Computed: true,
			},
			"model": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Description:         "Main model of this profile. Set together with model_provider; omit both to leave the model unmanaged.",
				MarkdownDescription: "Main model of this profile. Set together with `model_provider`; omit both to leave the model unmanaged and report what Hermes has. Hermes validates the pair against its model catalog and may normalize it; take the values from `hermes_model_options`.",
			},
			"model_provider": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Description:         "Model provider of this profile. Set together with model; omit both to leave the model unmanaged.",
				MarkdownDescription: "Model provider of this profile. Set together with `model`; omit both to leave the model unmanaged and report what Hermes has.",
			},
			"has_env": schema.BoolAttribute{
				Computed: true,
			},
			"skill_count": schema.Int64Attribute{
				Computed: true,
			},
			"gateway_running": schema.BoolAttribute{
				Computed: true,
			},
		},
	}
}
