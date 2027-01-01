import { useState } from 'react'
import { useParams, useNavigate, Link } from 'react-router-dom'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { api, ApiError } from '@/api/client'
import { Search, X } from 'lucide-react'
import { PageHeader } from '@/components/PageHeader'
import { QueryState } from '@/components/QueryState'
import { Skeleton } from '@/components/ui/skeleton'
import { useConfirm } from '@/lib/useConfirm'
import { Button, buttonVariants } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Field } from '@/components/Field'
import { formVideoError } from '@/lib/video'
import { FormVideoPicker } from '@/components/FormVideoPicker'
import { Alert } from '@/components/ui/alert'

export function EditExercise() {
  const { id } = useParams<{ id: string }>()
  const exerciseId = Number(id)
  const navigate = useNavigate()
  const { confirm, dialog: confirmDialog } = useConfirm()
  const queryClient = useQueryClient()

  const exerciseQuery = useQuery({
    queryKey: ['exercise', exerciseId],
    queryFn: () => api.getExercise(exerciseId),
    enabled: !isNaN(exerciseId),
  })
  const exercise = exerciseQuery.data

  const [name, setName] = useState('')
  const [tier, setTier] = useState('')
  const [formNotes, setFormNotes] = useState('')
  const [demoUrl, setDemoUrl] = useState('')
  const [restSeconds, setRestSeconds] = useState('')
  const [featured, setFeatured] = useState(false)
  const [initialized, setInitialized] = useState(false)
  const [error, setError] = useState('')
  const [demoUrlError, setDemoUrlError] = useState('')
  const [pickerOpen, setPickerOpen] = useState(false)

  if (exercise && !initialized) {
    setName(exercise.name)
    setTier(exercise.tier ?? '')
    setFormNotes(exercise.form_notes ?? '')
    setDemoUrl(exercise.demo_url ?? '')
    setRestSeconds(exercise.rest_seconds?.toString() ?? '')
    setFeatured(exercise.featured)
    setInitialized(true)
  }

  const mutation = useMutation({
    mutationFn: () => api.updateExercise(exerciseId, {
      name, tier,
      form_notes: formNotes || undefined,
      demo_url: demoUrl || undefined,
      rest_seconds: restSeconds ? parseInt(restSeconds) : undefined,
      featured,
    }),
    meta: { skipGlobalError: true }, // the form shows every error itself
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['exercise', exerciseId] })
      queryClient.invalidateQueries({ queryKey: ['exercises'] })
      navigate(`/exercises/${exerciseId}`)
    },
    onError: (err) => {
      const fieldError = formVideoError(err)
      setDemoUrlError(fieldError)
      setError(fieldError ? '' : err instanceof ApiError ? err.message : 'Failed to update exercise')
    },
  })

  const deleteMutation = useMutation({
    mutationFn: () => api.deleteExercise(exerciseId),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['exercises'] })
      navigate('/exercises')
    },
  })

  const header = <PageHeader title="Edit Exercise" back={{ to: `/exercises/${exerciseId}`, label: exercise?.name ?? 'Exercise' }} />
  if (!exercise) {
    return (
      <div className="max-w-lg">
        {header}
        <QueryState query={exerciseQuery} resource="exercise" skeleton="form">{() => null}</QueryState>
      </div>
    )
  }

  return (
    <div className="max-w-lg">
      {header}

      <form onSubmit={(e) => { e.preventDefault(); mutation.mutate() }} className="space-y-4">
        {error && (
          <Alert variant="destructive">{error}</Alert>
        )}

        <div>
          <Label htmlFor="name" >Name <span aria-hidden="true" className="text-destructive">*</span></Label>
          <Input id="name" type="text" value={name} onChange={e => setName(e.target.value)} required />
        </div>

        <div>
          <Label htmlFor="exercise-tier">Tier</Label>
          <Select value={tier} onValueChange={(val) => setTier(val ?? "")}>
            <SelectTrigger id="exercise-tier" className="w-full">
              <SelectValue placeholder="None" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="">None</SelectItem>
              <SelectItem value="foundational">Foundational</SelectItem>
              <SelectItem value="intermediate">Intermediate</SelectItem>
              <SelectItem value="sport_performance">Sport Performance</SelectItem>
            </SelectContent>
          </Select>
        </div>

        <div>
          <Label htmlFor="formNotes" >Form Notes</Label>
          <Textarea id="formNotes" value={formNotes} onChange={e => setFormNotes(e.target.value)} 
            />
        </div>

        <Field label="Form video link" id="demoUrl" hint="A YouTube or Vimeo link. Every athlete who does this lift sees it." error={demoUrlError}>
          {control => (
            <Input {...control} type="text" inputMode="url" autoCapitalize="none" value={demoUrl} onChange={e => { setDemoUrl(e.target.value); setDemoUrlError('') }} placeholder="https://..." />
          )}
        </Field>

        <Button type="button" variant="outline" onClick={() => setPickerOpen(true)}>
          <Search aria-hidden="true" /> Find form video
        </Button>

        <div>
          <Label htmlFor="rest" >Rest Timer (seconds)</Label>
          <Input id="rest" type="number" value={restSeconds} onChange={e => setRestSeconds(e.target.value)} min={0} />
        </div>

        <div className="flex items-center gap-2">
          <Checkbox id="featured" checked={featured} onCheckedChange={(checked) => setFeatured(checked)} />
          <Label htmlFor="featured">Featured lift</Label>
        </div>

        <div className="flex items-center justify-between pt-2">
          <div className="flex gap-3">
            <Button type="submit" disabled={mutation.isPending}
              >
              {mutation.isPending ? 'Saving...' : 'Save Changes'}
            </Button>
            <Link to={`/exercises/${exerciseId}`}
              className={buttonVariants({ variant: "outline" })}>
              Cancel
            </Link>
          </div>
          <Button variant="ghost" type="button" onClick={async () => { if (await confirm({ title: 'Delete Exercise', description: `Delete ${exercise?.name}? This will fail if workouts reference it.`, confirmLabel: 'Delete', variant: 'danger' })) deleteMutation.mutate() }}
            className="text-sm text-destructive hover:text-destructive/80">
            Delete
          </Button>
        </div>
      </form>

      {/* Outside the form, so a search never submits it. */}
      <FormVideoPicker
        exerciseId={exerciseId}
        exerciseName={exercise.name}
        open={pickerOpen}
        onOpenChange={setPickerOpen}
        onPick={url => { setDemoUrl(url); setDemoUrlError('') }}
      />

      <div className="mt-8">
        <ExerciseEquipmentSection exerciseId={exerciseId} />
      </div>

      {confirmDialog()}
    </div>
  )
}

function ExerciseEquipmentSection({ exerciseId }: { exerciseId: number }) {
  const queryClient = useQueryClient()
  const { confirm, dialog: confirmDialog } = useConfirm()
  const [selectedId, setSelectedId] = useState('')
  const [optional, setOptional] = useState(false)

  const { data: linked, isLoading } = useQuery({
    queryKey: ['exercise-equipment', exerciseId],
    queryFn: () => api.listExerciseEquipment(exerciseId),
    enabled: !isNaN(exerciseId),
  })

  const { data: all } = useQuery({
    queryKey: ['equipment'],
    queryFn: () => api.listEquipment(),
  })

  const addMutation = useMutation({
    mutationFn: (equipmentId: number) => api.addExerciseEquipment(exerciseId, equipmentId, optional),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['exercise-equipment', exerciseId] })
      setSelectedId('')
      setOptional(false)
    },
  })

  const removeMutation = useMutation({
    mutationFn: (equipmentId: number) => api.removeExerciseEquipment(exerciseId, equipmentId),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['exercise-equipment', exerciseId] }),
  })

  const linkedIds = new Set(linked?.map(l => l.EquipmentID) ?? [])
  const available = all?.filter(e => !linkedIds.has(e.id)) ?? []
  const required = linked?.filter(l => !l.Optional) ?? []
  const opt = linked?.filter(l => l.Optional) ?? []

  return (
    <div>
      <h2 className="text-lg font-semibold mb-1">Equipment Requirements</h2>
      <p className="text-xs text-muted-foreground mb-3">
        Used by the program compatibility check to confirm athletes have what they need.
      </p>

      {isLoading ? (
        <Skeleton className="h-16 w-full mb-4" />
      ) : (
        <div className="space-y-3 mb-4">
          {required.length > 0 && (
            <div>
              <p className="text-xs font-medium text-muted-foreground mb-1">Required</p>
              <div className="flex flex-wrap gap-2">
                {required.map(l => (
                  <EquipmentChip
                    key={l.ID}
                    name={l.EquipmentName}
                    onRemove={async () => {
                      if (await confirm({ title: 'Remove Equipment', description: `Remove ${l.EquipmentName} from this exercise?`, confirmLabel: 'Remove', variant: 'danger' }))
                        removeMutation.mutate(l.EquipmentID)
                    }}
                  />
                ))}
              </div>
            </div>
          )}
          {opt.length > 0 && (
            <div>
              <p className="text-xs font-medium text-muted-foreground mb-1">Optional</p>
              <div className="flex flex-wrap gap-2">
                {opt.map(l => (
                  <EquipmentChip
                    key={l.ID}
                    name={l.EquipmentName}
                    variant="outline"
                    onRemove={async () => {
                      if (await confirm({ title: 'Remove Equipment', description: `Remove ${l.EquipmentName} from this exercise?`, confirmLabel: 'Remove', variant: 'danger' }))
                        removeMutation.mutate(l.EquipmentID)
                    }}
                  />
                ))}
              </div>
            </div>
          )}
          {required.length === 0 && opt.length === 0 && (
            <p className="text-sm text-muted-foreground">No equipment linked. Anyone can do this lift.</p>
          )}
        </div>
      )}

      {available.length > 0 && (
        <div className="flex gap-2 items-end max-w-md flex-wrap">
          <div className="flex-1 min-w-50">
            <Label htmlFor="exercise-add-equipment">Add equipment</Label>
            <Select
              value={selectedId || null}
              onValueChange={(val) => setSelectedId(val ?? '')}
            >
              <SelectTrigger id="exercise-add-equipment" className="w-full">
                <SelectValue placeholder="Select...">
                  {(value: string | null) => {
                    if (!value) return 'Select...'
                    return available.find(e => String(e.id) === value)?.name ?? value
                  }}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                {available.map(e => (
                  <SelectItem key={e.id} value={String(e.id)}>{e.name}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="flex items-center gap-2 pb-2">
            <Checkbox id="opt-equip" checked={optional} onCheckedChange={(checked) => setOptional(checked)} />
            <Label htmlFor="opt-equip">Optional</Label>
          </div>
          <Button
            type="button"
            onClick={() => addMutation.mutate(parseInt(selectedId))}
            disabled={!selectedId || addMutation.isPending}
          >
            Add
          </Button>
        </div>
      )}
      {confirmDialog()}
    </div>
  )
}

function EquipmentChip({ name, onRemove, variant }: { name: string; onRemove: () => void; variant?: 'outline' }) {
  return (
    <span
      className={
        variant === 'outline'
          ? 'inline-flex items-center gap-1 rounded-full border border-border px-3 py-1 text-sm'
          : 'inline-flex items-center gap-1 rounded-full bg-muted px-3 py-1 text-sm'
      }
    >
      {name}
      <button
        type="button"
        onClick={onRemove}
        className="-my-1 -mr-2 ml-0.5 inline-flex size-8 items-center justify-center rounded-full text-muted-foreground hover:text-destructive focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
        aria-label={`Remove ${name}`}
      >
        <X className="size-3.5" aria-hidden="true" />
      </button>
    </span>
  )
}
