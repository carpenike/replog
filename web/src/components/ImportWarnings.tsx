import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'

export interface ImportWarning {
  entity: string
  field: string
  message: string
}

/** What an uploaded file holds that the import will drop or that looks wrong. */
export function ImportWarnings({ warnings }: { warnings?: ImportWarning[] }) {
  if (!warnings?.length) return null
  return (
    <Alert variant="warning" className="mb-4">
      <AlertTitle>{warnings.length === 1 ? '1 thing to check' : `${warnings.length} things to check`}</AlertTitle>
      <AlertDescription>
        <ul className="max-h-48 list-disc overflow-y-auto pl-4">
          {warnings.map((w, i) => <li key={i} className="break-words">{w.message}</li>)}
        </ul>
      </AlertDescription>
    </Alert>
  )
}
