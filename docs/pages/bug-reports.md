# Bug and feature reports

Send bug reports and feature requests from your app to your Shipeasy queue, and
say which customer a report is for with `Scope`.

## Setup

Reports are sent with a public **client** key (`sdk_client_…`) that has the
`tickets:public_create` scope. Turn on **Settings → Ops → Public intake** for the
project first.

```go
import (
    shipeasy "github.com/shipeasy-ai/sdk-go"
    "github.com/shipeasy-ai/sdk-go/bugreports"
)

shipeasy.Configure(shipeasy.Options{
    APIKey:    os.Getenv("SHIPEASY_SERVER_KEY"),
    ClientKey: os.Getenv("SHIPEASY_CLIENT_KEY"), // the PUBLIC client key
})
```

If you set `Options.Modules`, add `bugreports.Module` to the list. See
[Modules](modules.md).

## Report a bug

```go
ticket, err := bugreports.SubmitPublicBug(ctx, bugreports.Bug{
    Title:            "Checkout 500s on Safari", // required
    StepsToReproduce: "Open the cart on iOS Safari and tap the price row.",
    Priority:         "high", // nice_to_have | medium | high | critical
    Tags:             []string{"ios", "checkout"},
    User:             map[string]any{"user_id": u.ID}, // records the flags they had on
})
```

## Request a feature

```go
ticket, err := bugreports.SubmitPublicFeature(ctx, bugreports.FeatureRequest{
    Title:   "Dark mode", // required
    UseCase: "Reading at night",
})
```

Both return a `*Ticket` (`Number`, `Deduped`). The errors to expect are
`ErrNoClientKey`, `ErrPublicTicketsDisabled` (public intake is off, or the key
lacks the scope) and `ErrNetworkDisabled`: outside production, and in a test or
offline engine, nothing is sent.

New tickets wait as `pending_approval` until someone on your team approves them.
A repeat of an open ticket's title is added to that ticket instead of filing a
new one.

## File it for one customer (`Scope`)

When a request may only make sense for one of your customers, say who it is for.
It works on bugs and feature requests:

```go
ticket, err := bugreports.SubmitPublicFeature(ctx, bugreports.FeatureRequest{
    Title: "PO number on invoices",
    Scope: &bugreports.Scope{Attr: "org_id", Value: org.ID, Label: org.Name},
})
```

| Field | Required | Meaning |
| --- | --- | --- |
| `Value` | yes | The customer's id. A string: format a numeric id with `strconv`. Up to 200 characters. |
| `Attr` | no | The user attribute that holds that id. Defaults to `user_id`, one end user. |
| `Label` | no | The name shown on the ticket, up to 80 characters. Defaults to the id. |

`Attr` can be **any id field your app uses**: `user_id`, `org_id`, `workspace_id`
or your own. Use the same name you pass to the SDK when you read flags.

### What happens next

1. The ticket shows who it was filed for.
2. When an agent picks it up and the request looks specific to that customer, it
   asks your team who should get the change.
3. If someone answers **Only for Acme Inc**, Shipeasy creates a feature flag that
   is on for that customer and nobody else. The agent builds the change behind it.

Nothing is limited until a person picks that answer.

### Read the customer's flag

The flag matches on the field you filed with, so send that field with the user.
Do it here or in your `Attributes` transform:

```go
c := shipeasy.NewClient(shipeasy.User{"user_id": u.ID, "org_id": org.ID})
```

Then check the flag like any other:

```go
if c.GetFlag("customers/org_id__acme") {
    showPONumber()
}
```

- **Copy the key from the ticket.** It is `customers/<attr>__<value>` for simple
  ids. Ids with capitals or symbols get a short suffix.
- **One flag per customer.** Every change limited to the same customer shares it.
- **Until the flag exists, the read is `false`.** So is a user without the field.
