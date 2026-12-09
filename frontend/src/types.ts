export type EngineType =
  | 'paper'
  | 'purpur'
  | 'fabric'
  | 'neoforge'
  | 'vanilla'
  | 'bds'
  | 'powernukkitx';

export type ServerStatus =
  | 'offline'
  | 'installing'
  | 'starting'
  | 'online'
  | 'stopping'
  | 'sleeping'
  | 'error';

export type JVMPreset = 'standard' | 'aikar' | 'zgc';

export interface CrossPlayConfig {
  enabled: boolean;
  bedrockPort: number;
  floodgate: boolean;
  viaVersion: boolean;
}

export interface SpawnCoords {
  x: number;
  y: number;
  z: number;
}

export interface AutoBackupConfig {
  enabled: boolean;
  intervalMinutes: number;
  maxKeep: number;
  announceInGame: boolean;
}

export interface ChatCommandsConfig {
  enabled: boolean;
  requireOp: boolean;
  allowedPlayers?: string[];
}

export interface EcoConfig {
  enabled: boolean;
  mode: 'light' | 'sleep' | string;
  idleMinutes: number;
  idleTickRate: number;
  sleepMotd?: string;
}

export interface ServerInstance {
  id: string;
  name: string;
  engine: EngineType;
  mcVersion: string;
  crossPlay: CrossPlayConfig;
  javaPort: number;
  bedrockPort: number;
  memoryMB: number;
  jvmPreset: JVMPreset;
  javaPath?: string;
  autoRestart: boolean;
  autoBackup?: AutoBackupConfig;
  chatCommands?: ChatCommandsConfig;
  eco?: EcoConfig;
  offlineMode: boolean;
  allowCustomSkins?: boolean;
  eulaAccepted: boolean;
  createdAt: string;
  path: string;
  status: ServerStatus;
  activeWorld: string;
  worldSeed?: string;
  spawnCoords?: SpawnCoords;
  spawnBiome?: string;
  spawnPinned?: boolean;
  lastError?: string;
}

export interface AppConfig {
  dataDir: string;
  apiPort: number;
  bindAddress: string;
  remoteEnabled: boolean;
  pairingToken: string;
  language: 'tr' | 'en';
  systemLanguage?: 'tr' | 'en';
  archiveDir?: string;
  javaPath?: string;
  playitAutoStart: boolean;
  curseforgeApiKey?: string;
  p2pTurnEnabled?: boolean;
  p2pTurnUrl?: string;
  p2pTurnUser?: string;
  p2pTurnPass?: string;
  cloudflareTurnTokenId?: string;
  cloudflareTurnApiToken?: string;
  byovpsHost?: string;
  byovpsPort?: number;
  byovpsSecret?: string;
  nickname?: string;
  nicknamePrompted?: boolean;
}

export interface ConsoleLine {
  timestamp: string;
  level: string;
  text: string;
}

export interface PlayerInfo {
  name: string;
  platform: 'java' | 'bedrock' | string;
  joinedAt: string;
}

export interface ServerMetrics {
  serverId: string;
  status: ServerStatus;
  cpuPercent: number;
  memoryUsedMB: number;
  memoryMaxMB: number;
  uptimeSec: number;
  tps: number;
  playerCount: number;
  maxPlayers: number;
  players: PlayerInfo[];
  pid: number;
}

export interface SystemOverview {
  os: string;
  arch: string;
  platformMode: 'desktop' | 'headless' | 'android' | string;
  cpuModel: string;
  cpuCores: number;
  cpuPercent: number;
  ramTotalMB: number;
  ramUsedMB: number;
  ramFreeMB: number;
  diskTotalGB: number;
  diskFreeGB: number;
  javaDetected: boolean;
  javaVersion: string;
  javaPath: string;
  localIP: string;
  systemLanguage?: 'tr' | 'en' | string;
  archiveDir?: string;
}

export type PackageType = 'slsf' | 'slwp' | 'sltp';

export interface ArchiveSubdirs {
  root: string;
  mods: string;
  skins: string;
  servers: string;
  worlds: string;
  templates: string;
}

export interface ArchiveInfo {
  systemLanguage: 'tr' | 'en' | string;
  platformMode: string;
  dirs: ArchiveSubdirs;
}

export interface PackageJobStatus {
  id: string;
  kind: 'export' | 'import' | string;
  packageType: PackageType | string;
  phase: 'scanning' | 'packing' | 'extracting' | 'finalizing' | 'done' | 'error' | string;
  percent: number;
  processedBytes: number;
  totalBytes: number;
  processedFiles: number;
  totalFiles: number;
  currentFile?: string;
  filename?: string;
  outputPath?: string;
  serverId?: string;
  serverName?: string;
  engineAdaptedFrom?: string;
  engineAdaptedTo?: string;
  warnings?: string[];
  error?: string;
  done: boolean;
  updatedAt: string;
}

export interface EngineDescriptor {
  id: EngineType;
  name: string;
  edition: 'java' | 'bedrock' | 'hybrid' | string;
  supportsPlugins: boolean;
  supportsMods: boolean;
  supportsCrossPlay: boolean;
  supportedOnAndroid: boolean;
  descriptionTr: string;
  descriptionEn: string;
}

export interface ModrinthHit {
  project_id: string;
  slug: string;
  title: string;
  description: string;
  categories: string[];
  project_type: string;
  downloads: number;
  icon_url: string;
  author: string;
  versions: string[];
  source?: string;
  page_url?: string;
  download_url?: string;
  external?: boolean;
}

export interface ModrinthSearchResult {
  hits: ModrinthHit[];
  offset: number;
  limit: number;
  total_hits: number;
}

export interface InstalledAddon {
  name: string;
  kind: string;
  enabled: boolean;
  sizeBytes: number;
  modTime: string;
  path: string;
  uuid?: string;
  addonId?: string;
  displayName?: string;
  version?: string;
  missingDeps?: string[];
  warnings?: string[];
}

export interface AddonInstallResult {
  installed: string[];
  dependencies?: string[];
  missingDependencies?: string[];
  warnings?: string[];
}

export interface PackInfo {
  filename: string;
  kind: string;
  sha1: string;
  sizeBytes: number;
  urlPath: string;
  applied: boolean;
  modTime: string;
}

export interface WorldInfo {
  name: string;
  displayName?: string;
  edition: string;
  active: boolean;
  sizeBytes: number;
  hasNether: boolean;
  hasEnd: boolean;
  modTime: string;
}

export interface BackupInfo {
  filename: string;
  worldName: string;
  sizeBytes: number;
  createdAt: string;
}

export type WorldlineAccent = 'emerald' | 'violet' | 'cyan' | 'amber' | 'rose' | string;

export interface WorldlineNode {
  id: string;
  parentId?: string;
  name: string;
  note?: string;
  divergence: string;
  worldName: string;
  snapshotFile?: string;
  sizeBytes: number;
  playSeconds?: number;
  hasThumbnail: boolean;
  thumbnailSource?: string;
  thumbnailFile?: string;
  accentColor?: WorldlineAccent;
  x: number;
  y: number;
  createdAt: string;
  updatedAt: string;
}

export interface WorldlineGraph {
  serverId: string;
  activeNodeId: string;
  nodes: WorldlineNode[];
  updatedAt: string;
}

export interface WorldlineLayoutPoint {
  id: string;
  x: number;
  y: number;
}

export interface NetworkDiagnostics {
  localIP: string;
  publicIP: string;
  routerExternalIP: string;
  upnpAvailable: boolean;
  behindCGNAT: boolean;
  status: string;
  recommendation: string;
  e4mcRegion?: string;
  e4mcPingMs?: number;
  pinggyPingMs?: number;
  playitPingMs?: number;
  portwarpPingMs?: number;
  borePingMs?: number;
  ipv6Address?: string;
}

export interface TunnelState {
  installed: boolean;
  running: boolean;
  binaryPath: string;
  claimUrl: string;
  claimCode?: string;
  dashboardUrl?: string;
  accountStatus?: string;
  disabledTunnels?: number;
  javaAddress: string;
  bedrockAddress: string;
  addresses: string[];
  logs: string[];
  lastError?: string;
}

export interface PortwarpTunnelInfo {
  id?: string;
  name?: string;
  protocol?: string;
  publicAddr?: string;
  localPort?: number;
  status?: string;
}

export interface PortwarpState {
  installed: boolean;
  running: boolean;
  loggedIn: boolean;
  loggingIn?: boolean;
  version?: string;
  binaryPath?: string;
  account?: string;
  loginUrl?: string;
  loginCode?: string;
  dashboardUrl?: string;
  javaAddress?: string;
  bedrockAddress?: string;
  addresses?: string[];
  tunnels?: PortwarpTunnelInfo[];
  logs?: string[];
  lastError?: string;
}

export interface BoreState {
  running: boolean;
  serverHost: string;
  localPort: number;
  remotePort: number;
  address: string;
  latencyMs?: number;
  lastError?: string;
}

export interface E4mcState {
  running: boolean;
  region: string;
  relayHost: string;
  localPort: number;
  domain: string;
  latencyMs: number;
  notice?: string;
  lastError?: string;
}

export interface PinggyState {
  running: boolean;
  region: string;
  server: string;
  localPort: number;
  address: string;
  directIp?: string;
  latencyMs?: number;
  hasToken?: boolean;
  startedAt?: number;
  expiresAt?: number;
  lastError?: string;
}

export interface P2PPeerInfo {
  id: string;
  name: string;
  remoteAddr: string;
  latencyMs: number;
  connectedAt: number;
}

export interface P2PState {
  running: boolean;
  mode: '' | 'host' | 'join' | string;
  phase: 'idle' | 'discovering' | 'waiting' | 'punching' | 'relaying' | 'connected' | 'reconnecting' | 'error' | string;
  transportMode?: 'direct' | 'turn-relay' | string;
  relayServer?: string;
  roomCode?: string;
  serverName?: string;
  natType?: 'cone' | 'symmetric' | 'unknown' | string;
  publicEndpoint?: string;
  localJavaPort?: number;
  localBedrockPort?: number;
  localJavaAddr?: string;
  localBedrockAddr?: string;
  wantJava?: boolean;
  wantBedrock?: boolean;
  peerCount: number;
  peers?: P2PPeerInfo[];
  latencyMs?: number;
  signalingStatus?: string;
  lastError?: string;
}

export interface AutoTunnelResult {
  provider: 'e4mc' | 'pinggy' | 'bore' | string;
  nodeId?: string;
  latencyMs?: number;
  encrypted?: boolean;
  javaAddress?: string;
  bedrockAddress?: string;
  fallbackReason?: string;
  e4mc?: E4mcState;
  pinggy?: PinggyState;
  bore?: BoreState;
}

export interface IrohState {
  installed: boolean;
  running: boolean;
  mode: '' | 'host' | 'join' | string;
  ticket?: string;
  roomCode?: string;
  wantJava?: boolean;
  wantBedrock?: boolean;
  localPort?: number;
  localAddr?: string;
  localBedrockPort?: number;
  localBedrockAddr?: string;
  connectionMode?: 'idle' | 'direct' | 'relay' | 'mixed' | 'connecting' | string;
  peers?: number;
  rttMs?: number | null;
  reconnecting?: boolean;
  reconnectReason?: string;
  binaryPath?: string;
  logs?: string[];
  lastError?: string;
}

export interface BYOVPSState {
  running: boolean;
  vpsHost?: string;
  controlPort?: number;
  remoteJavaPort?: number;
  remoteBedrockPort?: number;
  localJavaPort?: number;
  localBedrockPort?: number;
  javaAddress?: string;
  bedrockAddress?: string;
  latencyMs?: number;
  lastError?: string;
}

export interface LiveOverview {
  servers: ServerInstance[];
  playit: TunnelState;
  portwarp: PortwarpState;
  bore: BoreState;
  e4mc: E4mcState;
  pinggy: PinggyState;
  p2p: P2PState;
  iroh?: IrohState;
  byovps?: BYOVPSState;
}

export interface DepsEnsureStatus {
  inProgress: boolean;
  done: boolean;
  javaDetected: boolean;
  javaVersion?: string;
  javaMajor?: number;
  targetMajor?: number;
  stage?: string;
  message?: string;
  percent: number;
  error?: string;
}

export interface CustomSkinInfo {
  name: string;
  variant: 'classic' | 'slim' | string;
  textureUrl?: string;
  width?: number;
  height?: number;
  updatedAt: string;
}

export interface CustomSkinsResponse {
  supported: boolean;
  mode: 'skinsrestorer' | 'bedrock_pack' | 'unsupported';
  hasPlugin: boolean;
  skins: CustomSkinInfo[];
  knownPlayers: string[];
  assignments?: Record<string, string>;
}

export interface CustomSkinUploadResult {
  skin: CustomSkinInfo;
  mode?: string;
  resized?: boolean;
  appliedTo?: string;
  appliedLive?: boolean;
  queuedForJoin?: boolean;
  hasPlugin?: boolean;
}

export interface OnlineSkinItem {
  id: string;
  name: string;
  author?: string;
  source: 'skinmc' | 'ncs' | 'mcskins' | 'mskins' | 'mineskin' | 'crafty' | 'player' | string;
  sourceLabel?: string;
  variant: 'classic' | 'slim' | string;
  textureHash?: string;
  textureUrl?: string;
  downloadUrl?: string;
  previewUrl: string;
  fallbackPreviewUrl: string;
  playersCount?: number;
  viewsCount?: number;
}

export interface OnlineSkinSearchResponse {
  query: string;
  source?: string;
  page: number;
  hasMore: boolean;
  skins: OnlineSkinItem[];
}
