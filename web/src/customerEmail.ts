import type { Customer } from './types'

// Address matches only propose candidates. Replies keep the original sender.
export function customerEmails(customer: Customer) {
  return [customer.email, ...(customer.contacts || []).map((c) => c.email)]
    .map((email) => email?.trim().toLowerCase())
    .filter((email): email is string => !!email)
}
export function addressMatches(customers: Customer[], sender: string) {
  const address = sender.trim().toLowerCase()
  return address ? customers.filter((customer) => customerEmails(customer).includes(address)) : []
}
