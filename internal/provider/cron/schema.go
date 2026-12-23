package cron

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func resourceSchema(_ context.Context, _ resource.SchemaRequest) schema.Schema {
	return schema.Schema{
		Description: "Manages one profile-scoped Hermes cron job.",
		MarkdownDescription: "Manages one profile-scoped Hermes cron job. " +
			"The resource manages agent prompts and scheduler configuration. `script` only names a file that is already on the Hermes host; " +
			"the resource never uploads a script or accepts a command line.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true,
			},
			"profile": schema.StringAttribute{
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Description:         "Lowercase Hermes profile that owns the job. Use `default` explicitly when intended.",
				MarkdownDescription: "Lowercase Hermes profile that owns the job. Use `default` explicitly when intended.",
			},
			"name": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "Optional human-readable job name. Hermes derives one from the prompt when omitted.",
				MarkdownDescription: "Optional human-readable job name. Hermes derives one from the prompt when omitted.",
			},
			"prompt": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "Prompt sent to the Hermes agent when the job runs.",
				MarkdownDescription: "Prompt sent to the Hermes agent when the job runs. Unless `no_agent` is `true`, at least one of `prompt`, `skills` or `script` is required.",
			},
			"schedule": schema.StringAttribute{
				Required:            true,
				Description:         "Hermes schedule expression, for example `every 1h` or a cron expression.",
				MarkdownDescription: "Hermes schedule expression, for example `every 1h` or a cron expression.",
			},
			"deliver": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("local"),
				Description:         "Delivery target such as `local` or a configured Hermes messaging platform.",
				MarkdownDescription: "Delivery target such as `local` or a configured Hermes messaging platform. The target must exist in Hermes at runtime.",
			},
			"skills": schema.ListAttribute{
				Optional:            true,
				Computed:            true,
				ElementType:         types.StringType,
				Description:         "Optional Hermes skills to invoke for the job.",
				MarkdownDescription: "Optional Hermes skills to invoke for the job.",
			},
			"model": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "Optional model override for this job.",
				MarkdownDescription: "Optional model override for this job.",
			},
			"model_provider": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "Optional model-provider override for this job.",
				MarkdownDescription: "Optional model-provider override for this job. The API field is `provider`.",
			},
			"base_url": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "Optional OpenAI-compatible base URL override for this job.",
				MarkdownDescription: "Optional OpenAI-compatible base URL override for this job.",
			},
			"script": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "File name of a script already present in the profile's scripts directory on the Hermes host; no paths or commands. Its output is added to the prompt, or is the whole job when no_agent is true. Set an empty string to remove it.",
				MarkdownDescription: "File name of a script already present in the profile's `scripts/` directory on the Hermes host; paths and command lines are refused. Its output is added to the prompt, or is the whole job when `no_agent` is `true`. Hermes runs `.sh` and `.bash` files with bash and anything else with Python. Set `\"\"` to remove it.",
			},
			"no_agent": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "Run only the script, with no model call, and deliver its output. Requires script.",
				MarkdownDescription: "Run only the script, with no model call, and deliver its output. Requires `script`.",
			},
			"reasoning_effort": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "Reasoning effort for this job: none, minimal, low, medium, high, xhigh, max, ultra or persistent. Set an empty string to follow the profile default.",
				MarkdownDescription: "Reasoning effort for this job: `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, `ultra` or `persistent`. Set `\"\"` to follow the profile default.",
			},
			"context_from": schema.ListAttribute{
				Optional:            true,
				Computed:            true,
				ElementType:         types.StringType,
				Description:         "Optional IDs of jobs whose latest output is included as context.",
				MarkdownDescription: "Optional IDs of jobs whose latest output is included as context.",
			},
			"enabled_toolsets": schema.ListAttribute{
				Optional:            true,
				Computed:            true,
				ElementType:         types.StringType,
				Description:         "Optional Hermes toolsets enabled for this job.",
				MarkdownDescription: "Optional Hermes toolsets enabled for this job.",
			},
			"workdir": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "Optional working directory for the job.",
				MarkdownDescription: "Optional working directory for the job.",
			},
			"timezone": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "IANA timezone the schedule is evaluated in, for example Europe/Warsaw. Omit to inherit the profile timezone. Requires Hermes 1.0.",
				MarkdownDescription: "IANA timezone the schedule is evaluated in, for example `Europe/Warsaw`. Omit to inherit the profile timezone. Requires Hermes 1.0.",
			},
			"grace_minutes": schema.Int64Attribute{
				Optional:            true,
				Computed:            true,
				Description:         "Minutes after a missed start in which the job may still run; 0 never catches up. Omit to use the window Hermes computes. Requires Hermes 1.0.",
				MarkdownDescription: "Minutes after a missed start in which the job may still run; `0` never catches up. Omit to use the window Hermes computes. Requires Hermes 1.0.",
			},
			"catch_up": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "Whether a run missed beyond the grace window is run once afterwards. Omit to follow the Hermes default. Requires Hermes 1.0.",
				MarkdownDescription: "Whether a run missed beyond the grace window is run once afterwards. Omit to follow the Hermes default. Requires Hermes 1.0.",
			},
			"wrap_response": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Description:         "Whether delivered output is wrapped in the cron header and footer. Omit to inherit the cron.wrap_response setting. Requires Hermes 1.0.",
				MarkdownDescription: "Whether delivered output is wrapped in the cron header and footer. Omit to inherit the `cron.wrap_response` setting. Requires Hermes 1.0.",
			},
			"paused": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
				Description:         "Whether the scheduler should keep this job paused.",
				MarkdownDescription: "Whether the scheduler should keep this job paused. Pausing preserves the durable job definition.",
			},
			"enabled": schema.BoolAttribute{
				Computed: true,
			},
			"state": schema.StringAttribute{
				Computed: true,
			},
			"next_run_at": schema.StringAttribute{
				Computed: true,
			},
			"last_run_at": schema.StringAttribute{
				Computed: true,
			},
			"last_status": schema.StringAttribute{
				Computed: true,
			},
		},
	}
}
