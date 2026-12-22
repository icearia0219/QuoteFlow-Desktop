export type Role = 'admin' | 'reviewer' | 'sales' | 'demo'
export type Member = {
  id: string
  name: string
  username: string
  role: Role
  teamId: string
  teamName: string
  personal?: boolean
}
export type Tier = { min: number; price: number }
export type Product = {
  id: string
  sku: string
  name: string
  unit: string
  aliases: string[]
  tiers: Tier[]
  stock: number
  reserved?: number
  leadDays: number
}
export type CustomerContact = { id?: string; name: string; phone: string; email: string; role: string }
export type Customer = {
  id: string
  name: string
  contact: string
  phone: string
  note: string
  email?: string
  contacts?: CustomerContact[]
}
export type Item = {
  productId: string
  sku: string
  name: string
  unit: string
  qty: number
  price: number
  standard: number
  evidence: string
}
export type Status = 'draft' | 'pending' | 'approved' | 'sent' | 'won' | 'lost'
export type Quote = {
  authorId?: string
  authorName?: string
  submittedBy?: string
  submitterName?: string
  reviewerName?: string
  issuer?: string
  terms?: string
  clientName?: string
  clientContact?: string
  id: string
  customerId: string
  version: number
  title: string
  status: Status
  date: string
  delivery: string
  followUp: string
  awaitCustomer?: boolean
  sentAt?: string
  note: string
  items: Item[]
  total: number
  questions: string[]
  warnings: string[]
  revision: number
}
export type Receipt = {
  amount: number
  reference: string
  at: string
  actorId: string
  actorName: string
  traceId: string
}
export type Order = {
  id: string
  quoteId: string
  quoteVersion: number
  customerId: string
  clientName: string
  title: string
  items: Item[]
  delivery: string
  total: number
  deposit: number
  paid: number
  status: 'reserved' | 'shipped' | 'completed' | 'cancelled'
  revision: number
  createdAt: string
  creatorName: string
  createTraceId: string
  shippedAt?: string
  tracking?: string
  shipperName?: string
  shipTraceId?: string
  cancelledAt?: string
  cancellerName?: string
  cancelTraceId?: string
  receipts: Receipt[]
  traceId: string
}
export type Step = { tool: string; detail: string }
export type PriceLookup = {
  sku: string
  name: string
  unit: string
  date: string
  status: 'matched' | 'conflict' | 'missing'
  price: number
  sources: {
    basis?: 'sent' | 'quote'
    id: string
    version: number
    date: string
    status: 'sent' | 'won'
    price: number
  }[]
}
export type OptionComparison = { options: Quote[]; reply: string; question?: string }
export type Result = {
  comparison?: OptionComparison
  messageId?: string
  traceId?: string
  mode: string
  engine: string
  draft: Quote
  trace: Step[]
  reply: string
  priceLookups?: PriceLookup[]
}
export type Log = {
  traceId?: string
  actorId?: string
  actorName?: string
  actorRole?: Role
  id: string
  at: string
  action: string
  quoteId: string
  orderId?: string
  customerId: string
  message: string
  trace: Step[]
  engine: string
}
export type InboxMessage = {
  threadId?: string
  subject?: string
  sentAt?: string
  id: string
  customerId: string
  roomId?: string
  connected?: boolean
  delivery?: 'sending' | 'accepted' | 'rejected' | 'unknown' | 'verified' | 'simulated'
  sendId?: string
  channel: 'wechat' | 'email' | 'phone' | 'other' | 'web' | 'wecom' | 'wechat_lab'
  text: string
  sender?: string
  externalId?: string
  status: 'open' | 'replied' | 'archived'
  revision: number
  createdAt: string
  createdBy: string
  updatedAt: string
  updatedBy: string
  traceId: string
  analysisId?: string
  baseId?: string
  quoteId?: string
  version?: number
  reply?: string
  repliedAt?: string
  repliedBy?: string
}
export type State = {
  agenda?: import('./Agenda').AgendaItem[]
  messages?: InboxMessage[]
  user: Member
  customers: Customer[]
  products: Product[]
  quotes: Quote[]
  orders?: Order[]
  history: Quote[]
  logs: Log[]
  today: string
  model: string
  selection?: import('./ModelSettings').Selection
  modelOptions?: import('./ModelSettings').Provider
  storage: string
  demo: boolean
  revision: number
}
