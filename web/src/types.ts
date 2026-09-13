export type ResourceType = "container" | "compose" | "image";
export type Action = string;

export interface PortMapping { host_ip?: string; host_port?: number; container_port: number; protocol: string }
export interface ContainerSummary {
  id: string; name: string; image: string; image_id: string; state: string; status: string; health?: string;
  created: string; ports: PortMapping[]; compose_project?: string; compose_service?: string; labels?: Record<string, string>;
}
export interface ContainerDetail extends ContainerSummary {
  command: string; working_dir?: string; restart_policy: string; restart_count: number; started_at?: string; finished_at?: string;
  exit_code: number; platform?: string; privileged: boolean; tty: boolean;
  networks: { name: string; ip_address?: string; aliases?: string[] }[];
  mounts: { type: string; name?: string; source?: string; destination: string; rw: boolean }[];
  env_keys?: string[];
}
export interface ContainerStats {
  id: string; read: string; cpu_percent: number; online_cpus: number; memory_usage: number; memory_limit: number; memory_percent: number;
  net_rx: number; net_tx: number; block_read: number; block_write: number; pids: number;
}
export interface ExecResult { exit_code: number; stdout: string; stderr: string; truncated: boolean; timed_out: boolean; duration_ms: number }
export interface ServiceView { name: string; containers: (ContainerSummary & { detail?: ContainerDetail })[] }
export interface ProjectView {
  name: string; managed: boolean; working_dir?: string; config_files?: string; services: ServiceView[];
  total: number; running: number; status: string; updated_at?: string;
}
export interface ComposeProject { name: string; compose_yaml: string; env_file: string; work_dir: string; created_at: string; updated_at: string }
export interface RunResult { verb: string; command: string[]; output: string; truncated: boolean; exit_code: number; duration_ms: number }
export interface ImageSummary { id: string; repo_tags: string[]; repo_digests: string[]; repositories: string[]; size: number; created: string; containers: number }
export interface ImageDetail extends ImageSummary { architecture: string; os: string; labels?: Record<string, string> }
export interface Agent {
  id: string; name: string; type: string; credential_prefix: string; status: "active" | "disabled";
  created_at: string; last_seen_at?: string; note: string; grant_count: number;
}
export interface InviteInfo { id: string; expires_at: string; claimed_at?: string; expired: boolean }
export interface Grant {
  id: string; agent_id: string; resource_type: ResourceType; resource_key: string; resource_label: string; actions: Action[];
  mode: "temporary" | "persistent"; duration_seconds: number; expires_at?: string; status: string; created_at: string;
  claimed_at?: string; updated_at: string; note: string; agent_name?: string; effective_status: string; invite?: InviteInfo;
}
export interface GrantWithInvite { grant: Grant; invite_url: string; invite_expires_at: string; sentence: string; sentence_en: string }
export interface AuditEntry {
  id: number; time: string; actor_type: string; agent_id?: string; agent_name?: string; grant_id?: string; resource_type?: string;
  resource_key?: string; resource_label?: string; action: string; result: string; error?: string; params?: Record<string, unknown>;
  duration_ms: number; channel: string;
}
export interface ActionMeta { action: string; label_zh: string; label_en: string; high_risk: boolean }
export interface Meta { version: string; public_url: string; actions: Record<ResourceType, ActionMeta[]>; presets: Record<ResourceType, Record<string, Action[]>> }
export interface HostInfo {
  name: string; server_version: string; operating_system: string; kernel_version: string; architecture: string; ncpu: number;
  mem_total: number; containers: number; containers_running: number; images: number;
}
export interface PortSpec { host_ip?: string; host_port: number; container_port: number; protocol: string }
export interface ContainerSpec {
  name: string; image: string; command?: string[]; entrypoint?: string[]; env: string[]; ports: PortSpec[]; volumes: string[];
  restart_policy: string; network?: string; networks?: Record<string, string[]>; labels?: Record<string, string>;
  working_dir?: string; user?: string; hostname?: string; privileged: boolean; extra_hosts?: string[]; cap_add?: string[];
}
export interface RecreateResult { old_id: string; new_id: string; name: string; pulled: boolean; pull_status?: string; warnings?: string[] }
export interface RecreateOutput { result: RecreateResult; container?: ContainerDetail; migrated_grants: number }
