// SPDX-License-Identifier: AGPL-3.0-or-later
//
// An optional starting set of categories, offered when there are none.
// [name, kind, [subcategories]]. Rename, hide or delete any of them later.

export const STARTER_CATEGORIES = [
  ['Salary', 'income', []],
  ['Bonus', 'income', []],
  ['Interest Income', 'income', []],
  ['Dividends', 'income', []],
  ['Gifts Received', 'income', []],
  ['Refunds', 'income', []],
  ['Other Income', 'income', []],

  ['Auto', 'expense', ['Fuel', 'Insurance', 'Loan Interest', 'Parking and Tolls', 'Registration', 'Service']],
  ['Bank Fees', 'expense', []],
  ['Charity', 'expense', []],
  ['Childcare', 'expense', []],
  ['Clothing', 'expense', []],
  ['Dining', 'expense', []],
  ['Education', 'expense', []],
  ['Entertainment', 'expense', []],
  ['Gifts Given', 'expense', []],
  ['Groceries', 'expense', []],
  ['Healthcare', 'expense', ['Dental', 'Doctor', 'Insurance', 'Pharmacy', 'Vision']],
  ['Home', 'expense', ['Furnishings', 'Insurance', 'Maintenance', 'Mortgage Interest', 'Rent']],
  ['Insurance', 'expense', ['Life', 'Umbrella']],
  ['Personal Care', 'expense', []],
  ['Pets', 'expense', []],
  ['Shopping', 'expense', []],
  ['Subscriptions', 'expense', []],
  ['Taxes', 'expense', ['Federal Income', 'State Income', 'Local Income', 'Property', 'Social Security', 'Medicare']],
  ['Travel', 'expense', []],
  ['Utilities', 'expense', ['Electric', 'Gas', 'Internet', 'Phone', 'Trash', 'Water']],
  ['Miscellaneous', 'expense', []],
]
