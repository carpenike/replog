import type { AccessoryPlanData, APIError, Athlete, AthleteCard, CalendarData, ComplianceData, PushConfig, RestAlertResult, AthleteEquipmentData, AthleteExerciseData, BodyWeight, BodyWeightPage, ConditioningSession, CreatedLoginToken, CycleReviewData, EquipmentData, Exercise, ExerciseEquipmentData, ExerciseSwap, ExerciseHistoryPageData, IssuedServiceToken, JournalEntry, LoadSummary, LoginTokenData, MilestonesData, MissingTMData, Notification, PitchSmartStatus, PrescriptionData, ProgramCompatibilityData, ProgramDayChoice, ProgressData, ProgressionRuleData, ProgramTemplate, RecordsData, RecoveryCheckin, SeasonPhase, ServiceTokenData, SetType, SetVideo, SettingCategoryData, CreatedVideoShare, SharedVideo, VideoShare, VideoShareList, SkillSession, ThrowingSession, TrainingMax, UnreviewedWorkoutData, User, UserPreferences, UserWithAthlete, WhiteboardData, Workout, WorkoutDetailData, WorkoutPage, WorkoutSet } from './types';
import type { AthleteProgram, FormVideoSearchResponse, PlateSetup, PlateSetupPreset, PlateSetupRequest } from './schemas';

// Request payload shapes for the multi-modal logbook (HOF-011), mirroring the
// *Request structs in internal/api/requests.go.
export interface ThrowingSessionInput {
  date: string;
  throw_type: string;
  throw_count?: number;
  max_intent?: number;
  velocity?: number;
  fatigue?: boolean;
  pain?: boolean;
  source?: string;
  team?: string;
  notes?: string;
}

export interface ConditioningIntervalInput {
  interval_number: number;
  work_seconds?: number;
  work_distance?: number;
  rest_seconds?: number;
  notes?: string;
}

export interface ConditioningSessionInput {
  date: string;
  modality: string;
  session_type: string;
  total_distance?: number;
  distance_unit?: string;
  duration_seconds?: number;
  avg_hr?: number;
  rpe?: number;
  notes?: string;
  intervals?: ConditioningIntervalInput[];
}

export interface SkillSessionInput {
  date: string;
  skill_type: string;
  rep_count?: number;
  load_kg?: number;
  velocity?: number;
  duration_seconds?: number;
  notes?: string;
}

export interface RecoveryCheckinInput {
  date: string;
  sleep_hours?: number;
  soreness?: number;
  energy?: number;
  mood?: number;
  notes?: string;
}

export interface SeasonPhaseInput {
  sport?: string;
  phase: string;
  start_date: string;
  end_date?: string;
  notes?: string;
}

export interface DashboardStats {
  week_sessions: number;
  week_volume: number;
  total_athletes: number;
  trained_this_week: number;
  consecutive_weeks: number;
}

export interface ReviewStatsData {
  pending_count: number;
  approved_count: number;
  needs_work: number;
}

export interface DashboardData {
  stats: DashboardStats | null;
  review_stats: ReviewStatsData | null;
  athletes: AthleteCard[];
}

class ApiClient {
  private baseUrl = '';

  private async request<T>(path: string, options: RequestInit = {}): Promise<T> {
    const headers: Record<string, string> = {
      'Accept': 'application/json',
      'Content-Type': 'application/json',
      ...options.headers as Record<string, string>,
    }

    let res: Response
    try {
      res = await fetch(`${this.baseUrl}${path}`, {
        ...options,
        headers,
        credentials: 'include',
      })
    } catch {
      if (!navigator.onLine) {
        throw new ApiError('You appear to be offline. Check your connection.', 0)
      }
      throw new ApiError('Unable to reach the server. Please try again.', 0)
    }

    if (!res.ok) {
      // Session expired — redirect to login.
      if (res.status === 401 && !path.includes('/login') && !path.includes('/me')) {
        const returnTo = encodeURIComponent(window.location.pathname)
        window.location.href = `/?returnTo=${returnTo}`
        throw new ApiError('Session expired', 401)
      }
      // Access denied — clear error message.
      if (res.status === 403) {
        throw new ApiError('You don\'t have permission to perform this action.', 403)
      }
      const body = await res.json().catch(() => ({ error: res.statusText, code: res.status })) as APIError;
      throw new ApiError(body.error, body.code, body.details);
    }

    return res.json() as Promise<T>;
  }

  // Auth
  async me(): Promise<User> {
    return this.request<User>('/api/me');
  }

  async tokenLogin(token: string): Promise<{ status: string; redirect: string }> {
    return this.request(`/api/auth/token/${encodeURIComponent(token)}`);
  }

  // Impersonation
  async startImpersonation(userId: number): Promise<void> {
    await this.request(`/api/admin/impersonate/${userId}`, { method: 'POST' });
  }

  async stopImpersonation(): Promise<void> {
    await this.request('/api/admin/stop-impersonating', { method: 'POST' });
  }


  async dashboard(): Promise<DashboardData> {
    return this.request<DashboardData>('/api/dashboard');
  }

  // Avatars
  async uploadAvatar(file: File): Promise<{ avatar_url: string }> {
    const formData = new FormData()
    formData.append('avatar', file)
    const res = await fetch(`${this.baseUrl}/api/avatars/upload`, {
      method: 'POST',
      body: formData,
      credentials: 'include',
      headers: { 'Accept': 'application/json' },
    })
    if (!res.ok) throw new ApiError((await res.json()).error ?? 'Upload failed', res.status)
    return res.json()
  }

  async deleteAvatar(): Promise<void> {
    await this.request('/api/avatars/delete', { method: 'POST' });
  }

  // Notification Preferences
  async listNotificationPreferences(): Promise<{ type: string; in_app: boolean; external: boolean }[]> {
    return this.request('/api/notifications/preferences');
  }

  async updateNotificationPreference(type: string, inApp: boolean, external: boolean): Promise<void> {
    await this.request('/api/notifications/preferences', { method: 'PUT', body: JSON.stringify({ type, in_app: inApp, external }) });
  }

  // Program Copy Week
  async copyWeek(programId: number, sourceWeek: number, targetWeek: number): Promise<{ sets_copied: number }> {
    return this.request(`/api/programs/${programId}/copy-week`, { method: 'POST', body: JSON.stringify({ source_week: sourceWeek, target_week: targetWeek }) });
  }

  // Test Connections
  async testLLMConnection(): Promise<{ success: boolean; error?: string }> {
    return this.request('/api/admin/settings/test-llm', { method: 'POST' });
  }

  async testNotifyConnection(): Promise<{ success: boolean; error?: string }> {
    return this.request('/api/admin/settings/test-notify', { method: 'POST' });
  }

  async login(username: string, password: string): Promise<User> {
    return this.request<User>('/api/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    });
  }

  async logout(): Promise<void> {
    await this.request<void>('/api/logout', { method: 'POST' });
  }

  // Athletes
  async listAthletes(): Promise<AthleteCard[]> {
    return this.request<AthleteCard[]>('/api/athletes');
  }

  async getAthlete(id: number): Promise<Athlete> {
    return this.request<Athlete>(`/api/athletes/${id}`);
  }

  async createAthlete(data: { name: string; tier?: string; notes?: string; goal?: string; date_of_birth?: string; grade?: string; gender?: string; track_body_weight?: boolean }): Promise<Athlete> {
    return this.request<Athlete>('/api/athletes', { method: 'POST', body: JSON.stringify(data) });
  }

  async updateAthlete(id: number, data: { name: string; tier?: string; notes?: string; goal?: string; date_of_birth?: string; grade?: string; gender?: string; track_body_weight?: boolean }): Promise<Athlete> {
    return this.request<Athlete>(`/api/athletes/${id}`, { method: 'PUT', body: JSON.stringify(data) });
  }

  async deleteAthlete(id: number): Promise<void> {
    await this.request(`/api/athletes/${id}`, { method: 'DELETE' });
  }

  // Data export — returns a Blob so the caller can trigger a file download.
  // Follows the client's /api prefix convention: GET /api/athletes/{id}/export/{format}.
  async exportAthlete(id: number, format: 'json' | 'csv'): Promise<Blob> {
    const res = await fetch(`${this.baseUrl}/api/athletes/${id}/export/${format}`, {
      credentials: 'include',
      headers: { 'Accept': format === 'json' ? 'application/json' : 'text/csv' },
    });
    if (!res.ok) {
      const body = await res.json().catch(() => ({ error: res.statusText, code: res.status })) as APIError;
      throw new ApiError(body.error, body.code, body.details);
    }
    return res.blob();
  }

  // Exercises
  async listExercises(): Promise<Exercise[]> {
    return this.request<Exercise[]>('/api/exercises');
  }

  async getExercise(id: number): Promise<Exercise> {
    return this.request<Exercise>(`/api/exercises/${id}`);
  }

  async createExercise(data: { name: string; tier?: string; form_notes?: string; demo_url?: string; rest_seconds?: number; featured?: boolean }): Promise<Exercise> {
    return this.request<Exercise>('/api/exercises', { method: 'POST', body: JSON.stringify(data) });
  }

  async updateExercise(id: number, data: { name: string; tier?: string; form_notes?: string; demo_url?: string; rest_seconds?: number; featured?: boolean }): Promise<Exercise> {
    return this.request<Exercise>(`/api/exercises/${id}`, { method: 'PUT', body: JSON.stringify(data) });
  }

  /** Ask YouTube for form videos. Each new search spends one of about 100 a day. */
  async searchFormVideos(exerciseId: number, query: string): Promise<FormVideoSearchResponse> {
    return this.request<FormVideoSearchResponse>(`/api/exercises/${exerciseId}/form-videos?${new URLSearchParams({ q: query })}`);
  }

  async deleteExercise(id: number): Promise<void> {
    await this.request(`/api/exercises/${id}`, { method: 'DELETE' });
  }

  // Workouts
  async listWorkouts(athleteId: number, offset = 0): Promise<WorkoutPage> {
    return this.request<WorkoutPage>(`/api/athletes/${athleteId}/workouts?offset=${offset}`);
  }

  async getWorkout(athleteId: number, workoutId: number): Promise<WorkoutDetailData> {
    return this.request(`/api/athletes/${athleteId}/workouts/${workoutId}`);
  }

  // Form-check videos. The upload bypasses request() (multipart, no JSON
  // Content-Type) and is excluded from the service worker's offline queue.
  async uploadSetVideo(athleteId: number, workoutId: number, setId: number, file: File): Promise<SetVideo> {
    const formData = new FormData()
    formData.append('video', file)
    let res: Response
    try {
      res = await fetch(`${this.baseUrl}${setVideoPath(athleteId, workoutId, setId)}`, {
        method: 'POST',
        body: formData,
        credentials: 'include',
        headers: { 'Accept': 'application/json' },
      })
    } catch {
      throw new ApiError('Upload failed — check your connection and try again.', 0)
    }
    if (!res.ok) {
      const body = await res.json().catch(() => ({ error: res.statusText, code: res.status })) as APIError
      throw new ApiError(body.error ?? 'Upload failed', res.status)
    }
    return res.json()
  }

  async deleteSetVideo(athleteId: number, workoutId: number, setId: number): Promise<void> {
    await this.request(setVideoPath(athleteId, workoutId, setId), { method: 'DELETE' })
  }

  async commentSetVideo(athleteId: number, workoutId: number, setId: number, comment: string): Promise<SetVideo> {
    return this.request(`${setVideoPath(athleteId, workoutId, setId)}/comment`, { method: 'PUT', body: JSON.stringify({ comment }) })
  }

  // Form-check share links (owner side). The paths sit under .../video, so
  // the service worker neither caches nor queues them (see swRoutes).
  async listVideoShares(athleteId: number, workoutId: number, setId: number, includeInactive = false): Promise<VideoShareList> {
    const q = includeInactive ? '?include_inactive=true' : ''
    return this.request(`${setVideoPath(athleteId, workoutId, setId)}/shares${q}`, { cache: 'no-store' })
  }

  async createVideoShare(athleteId: number, workoutId: number, setId: number, body: { expires_in_hours: number; label?: string }): Promise<CreatedVideoShare> {
    return this.request(`${setVideoPath(athleteId, workoutId, setId)}/shares`, { method: 'POST', body: JSON.stringify(body), cache: 'no-store' })
  }

  async revokeVideoShare(athleteId: number, workoutId: number, setId: number, shareId: number): Promise<VideoShare> {
    return this.request(`${setVideoPath(athleteId, workoutId, setId)}/shares/${shareId}`, { method: 'DELETE' })
  }

  // Public share-link viewer. Bypasses request(): no session cookie is sent
  // and a failure never redirects to login (the viewer has no account).
  async getSharedVideo(token: string): Promise<SharedVideo> {
    let res: Response
    try {
      res = await fetch(`${this.baseUrl}${sharedVideoPath(token)}`, {
        credentials: 'omit',
        cache: 'no-store',
        referrerPolicy: 'no-referrer',
        headers: { 'Accept': 'application/json' },
      })
    } catch {
      throw new ApiError('Unable to reach the server. Please try again.', 0)
    }
    if (!res.ok) {
      throw new ApiError(res.status === 429 ? 'Too many requests. Wait a minute and try again.' : 'This link is not available.', res.status)
    }
    return res.json()
  }

  // Whiteboard / TV mode (read-only).
  async getWhiteboard(athleteIds: number[] = []): Promise<WhiteboardData> {
    const q = athleteIds.length ? `?athletes=${athleteIds.join(',')}` : ''
    return this.request<WhiteboardData>(`/api/whiteboard${q}`)
  }

  // Exercise swaps: the athlete swaps a prescribed lift for one with the same
  // movement pattern. Recorded for the coach's review; the program is unchanged.
  async listExerciseSubstitutes(athleteId: number, exerciseId: number): Promise<Exercise[]> {
    return this.request<Exercise[]>(`/api/athletes/${athleteId}/exercises/${exerciseId}/substitutes`);
  }

  async createExerciseSwap(athleteId: number, workoutId: number, data: { from_exercise_id: number; to_exercise_id: number; reason?: string }): Promise<ExerciseSwap> {
    return this.request<ExerciseSwap>(`/api/athletes/${athleteId}/workouts/${workoutId}/swaps`, {
      method: 'POST',
      body: JSON.stringify(data),
    });
  }

  async deleteExerciseSwap(athleteId: number, workoutId: number, swapId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/workouts/${workoutId}/swaps/${swapId}`, { method: 'DELETE' });
  }

  /**
   * `program.link` links the session to the program assigned on `date` and
   * stores its program week/day: `week`/`day` when given, otherwise the next
   * day the prescription shows (ADR 028).
   */
  async createWorkout(
    athleteId: number,
    date: string,
    notes = '',
    fromPrescription = false,
    program?: ProgramDayChoice,
  ): Promise<Workout> {
    const body: Record<string, unknown> = { date, notes, from_prescription: fromPrescription };
    if (program?.link) body.link_program = true;
    if (program?.day) {
      body.program_day = program.day;
      if (program.week) body.program_week = program.week;
    }
    return this.request<Workout>(`/api/athletes/${athleteId}/workouts`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  }

  async deleteWorkout(athleteId: number, workoutId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/workouts/${workoutId}`, { method: 'DELETE' });
  }

  async updateWorkoutNotes(athleteId: number, workoutId: number, notes: string): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/workouts/${workoutId}/notes`, {
      method: 'PUT',
      body: JSON.stringify({ notes }),
    });
  }

  // Workout Sets
  async addSet(athleteId: number, workoutId: number, data: { exercise_id: number; reps: number; weight?: number; rpe?: number; rep_type?: string; category?: string; notes?: string; set_type?: SetType }): Promise<WorkoutSet> {
    return this.request<WorkoutSet>(`/api/athletes/${athleteId}/workouts/${workoutId}/sets`, {
      method: 'POST',
      body: JSON.stringify(data),
    });
  }

  async updateSet(athleteId: number, workoutId: number, setId: number, data: { reps: number; weight?: number; rpe?: number; notes?: string; set_type?: SetType }): Promise<WorkoutSet> {
    return this.request<WorkoutSet>(`/api/athletes/${athleteId}/workouts/${workoutId}/sets/${setId}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    });
  }

  async deleteSet(athleteId: number, workoutId: number, setId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/workouts/${workoutId}/sets/${setId}`, { method: 'DELETE' });
  }

  // Assignments
  async listAssignments(athleteId: number, includeInactive = false): Promise<AthleteExerciseData[]> {
    const qs = includeInactive ? '?include_inactive=true' : ''
    return this.request(`/api/athletes/${athleteId}/assignments${qs}`);
  }

  async assignExercise(athleteId: number, exerciseId: number, targetReps = 0): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/assignments`, { method: 'POST', body: JSON.stringify({ exercise_id: exerciseId, target_reps: targetReps }) });
  }

  async deactivateAssignment(athleteId: number, assignmentId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/assignments/${assignmentId}/deactivate`, { method: 'POST' });
  }

  // ReactivateAssignment creates a fresh active row for an exercise that was
  // previously deactivated. Functionally equivalent to assignExercise (the
  // schema's unique-WHERE-active=1 index lets inactive rows coexist), exposed
  // separately to match the backend route.
  async reactivateAssignment(athleteId: number, exerciseId: number, targetReps = 0): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/assignments/reactivate`, {
      method: 'POST',
      body: JSON.stringify({ exercise_id: exerciseId, target_reps: targetReps }),
    });
  }

  // Program Compatibility
  async checkProgramCompatibility(athleteId: number, templateId: number): Promise<ProgramCompatibilityData> {
    return this.request(`/api/athletes/${athleteId}/program-compatibility?template_id=${templateId}`);
  }

  // Body Weights
  async listBodyWeights(athleteId: number, offset = 0): Promise<BodyWeightPage> {
    return this.request<BodyWeightPage>(`/api/athletes/${athleteId}/body-weights?offset=${offset}`);
  }

  async createBodyWeight(athleteId: number, date: string, weight: number, notes = ''): Promise<BodyWeight> {
    return this.request<BodyWeight>(`/api/athletes/${athleteId}/body-weights`, {
      method: 'POST',
      body: JSON.stringify({ date, weight, notes }),
    });
  }

  async deleteBodyWeight(athleteId: number, bwId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/body-weights/${bwId}`, { method: 'DELETE' });
  }

  // Training Maxes
  async listTrainingMaxes(athleteId: number): Promise<TrainingMax[]> {
    return this.request<TrainingMax[]>(`/api/athletes/${athleteId}/training-maxes`);
  }

  async listMissingTMs(athleteId: number, templateId: number): Promise<MissingTMData[]> {
    return this.request(`/api/athletes/${athleteId}/missing-tms?template_id=${templateId}`);
  }

  async batchSetTMs(athleteId: number, maxes: { exercise_id: number; weight: number }[]): Promise<{ set: number }> {
    return this.request(`/api/athletes/${athleteId}/batch-tms`, { method: 'POST', body: JSON.stringify({ maxes }) });
  }

  async getTrainingMaxHistory(athleteId: number, exerciseId: number): Promise<TrainingMax[]> {
    return this.request<TrainingMax[]>(`/api/athletes/${athleteId}/exercises/${exerciseId}/training-maxes`);
  }

  async createTrainingMax(athleteId: number, data: { exercise_id: number; weight: number; effective_date?: string; notes?: string }): Promise<TrainingMax> {
    return this.request<TrainingMax>(`/api/athletes/${athleteId}/training-maxes`, {
      method: 'POST',
      body: JSON.stringify(data),
    });
  }

  // Equipment
  async listEquipment(): Promise<EquipmentData[]> {
    return this.request('/api/equipment');
  }

  async createEquipment(name: string, description = ''): Promise<EquipmentData> {
    return this.request('/api/equipment', { method: 'POST', body: JSON.stringify({ name, description }) });
  }

  async deleteEquipmentItem(id: number): Promise<void> {
    await this.request(`/api/equipment/${id}`, { method: 'DELETE' });
  }

  async updateEquipment(id: number, name: string, description = ''): Promise<EquipmentData> {
    return this.request(`/api/equipment/${id}`, { method: 'PUT', body: JSON.stringify({ name, description }) });
  }

  async listExerciseEquipment(exerciseId: number): Promise<ExerciseEquipmentData[]> {
    return this.request(`/api/exercises/${exerciseId}/equipment`);
  }

  async addExerciseEquipment(exerciseId: number, equipmentId: number, optional = false): Promise<void> {
    await this.request(`/api/exercises/${exerciseId}/equipment`, { method: 'POST', body: JSON.stringify({ equipment_id: equipmentId, optional }) });
  }

  async removeExerciseEquipment(exerciseId: number, equipmentId: number): Promise<void> {
    await this.request(`/api/exercises/${exerciseId}/equipment/${equipmentId}`, { method: 'DELETE' });
  }

  async listAthleteEquipment(athleteId: number): Promise<AthleteEquipmentData[]> {
    return this.request(`/api/athletes/${athleteId}/equipment`);
  }

  async addAthleteEquipment(athleteId: number, equipmentId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/equipment`, { method: 'POST', body: JSON.stringify({ equipment_id: equipmentId }) });
  }

  async removeAthleteEquipment(athleteId: number, equipmentId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/equipment/${equipmentId}`, { method: 'DELETE' });
  }

  // Cycle Review
  async getCycleReview(athleteId: number): Promise<CycleReviewData> {
    return this.request(`/api/athletes/${athleteId}/cycle-review`);
  }

  async applyTMBumps(athleteId: number, bumps: { exercise_id: number; new_weight: number }[]): Promise<{ applied: number }> {
    return this.request(`/api/athletes/${athleteId}/cycle-review`, { method: 'POST', body: JSON.stringify({ bumps }) });
  }

  // Prescription
  /** Today's prescription, or the given program week/day's. */
  async getPrescription(athleteId: number, choice?: { week: number; day: number }): Promise<PrescriptionData> {
    const query = choice ? `?week=${choice.week}&day=${choice.day}` : '';
    return this.request(`/api/athletes/${athleteId}/prescription${query}`);
  }

  // Programs
  async listProgramTemplates(athleteId?: number): Promise<ProgramTemplate[]> {
    const qs = athleteId != null ? `?athlete_id=${athleteId}` : '';
    return this.request<ProgramTemplate[]>(`/api/programs${qs}`);
  }

  async getProgramTemplate(id: number): Promise<{ program: ProgramTemplate; sets: unknown[] }> {
    return this.request(`/api/programs/${id}`);
  }

  async createProgramTemplate(data: { name: string; description?: string; num_weeks: number; num_days: number; is_loop?: boolean; audience?: string; athlete_id?: number }): Promise<ProgramTemplate> {
    return this.request<ProgramTemplate>('/api/programs', { method: 'POST', body: JSON.stringify(data) });
  }

  async updateProgramTemplate(id: number, data: { name: string; description?: string; num_weeks: number; num_days: number; is_loop?: boolean }): Promise<ProgramTemplate> {
    return this.request<ProgramTemplate>(`/api/programs/${id}`, { method: 'PUT', body: JSON.stringify(data) });
  }

  async deleteProgramTemplate(id: number): Promise<void> {
    await this.request(`/api/programs/${id}`, { method: 'DELETE' });
  }

  // Prescribed Sets
  async addPrescribedSet(programId: number, data: { exercise_id: number; week: number; day: number; set_number: number; reps?: number | null; percentage?: number | null; absolute_weight?: number | null; rest_seconds?: number | null; sort_order?: number; rep_type?: string; notes?: string; reps_max?: number | null; rir_min?: number | null; rir_max?: number | null; non_working?: boolean; group_key?: string; prescribed_rpe?: number | null; group_label?: string }): Promise<void> {
    await this.request(`/api/programs/${programId}/sets`, { method: 'POST', body: JSON.stringify(data) });
  }

  async updatePrescribedSet(programId: number, setId: number, data: { exercise_id: number; set_number: number; reps?: number | null; percentage?: number | null; absolute_weight?: number | null; rest_seconds?: number | null; sort_order?: number; rep_type?: string; notes?: string; /** 0 clears */ reps_max?: number; /** negative clears the RIR range */ rir_min?: number; rir_max?: number; non_working?: boolean; /** "" ungroups; omit to keep */ group_key?: string; prescribed_rpe?: number | null; group_label?: string }): Promise<void> {
    await this.request(`/api/programs/${programId}/sets/${setId}`, { method: 'PUT', body: JSON.stringify(data) });
  }

  async deletePrescribedSet(programId: number, setId: number): Promise<void> {
    await this.request(`/api/programs/${programId}/sets/${setId}`, { method: 'DELETE' });
  }

  // Progression Rules
  async listProgressionRules(programId: number): Promise<ProgressionRuleData[]> {
    return this.request(`/api/programs/${programId}/rules`);
  }

  async setProgressionRule(programId: number, exerciseId: number, increment: number): Promise<void> {
    await this.request(`/api/programs/${programId}/rules`, { method: 'POST', body: JSON.stringify({ exercise_id: exerciseId, increment }) });
  }

  async deleteProgressionRule(programId: number, ruleId: number): Promise<void> {
    await this.request(`/api/programs/${programId}/rules/${ruleId}`, { method: 'DELETE' });
  }

  async listAthletePrograms(athleteId: number): Promise<AthleteProgram[]> {
    return this.request(`/api/athletes/${athleteId}/programs`);
  }

  // AI Coach generation (ADR 015) — page-specific shapes returned as
  // `unknown` and cast at the call site; the inline GeneratePage types
  // are the source of truth until the OpenAPI-generated client lands.
  async getGenerateForm(athleteId: number): Promise<unknown> {
    return this.request(`/api/athletes/${athleteId}/generate`);
  }

  async startGeneration(athleteId: number, body: Record<string, unknown>): Promise<unknown> {
    return this.request(`/api/athletes/${athleteId}/generate`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  }

  async pollGeneration(athleteId: number, generationId: number): Promise<unknown> {
    return this.request(`/api/athletes/${athleteId}/generations/${generationId}`);
  }

  async cancelGeneration(athleteId: number, generationId: number): Promise<unknown> {
    return this.request(`/api/athletes/${athleteId}/generations/${generationId}/cancel`, { method: 'POST' });
  }

  async executeGeneration(athleteId: number, generationId: number): Promise<unknown> {
    return this.request(`/api/athletes/${athleteId}/generations/${generationId}/execute`, {
      method: 'POST',
      body: '{}',
    });
  }

  // Ad-hoc WOD generator (HOF-015). Reuses pollGeneration/cancelGeneration
  // for status + cancel; startWOD enqueues and logWOD commits the result as
  // an ad-hoc resistance workout (or returns a 409 collision body).
  async startWOD(athleteId: number, body: Record<string, unknown> = {}): Promise<unknown> {
    return this.request(`/api/athletes/${athleteId}/wod`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  }

  async logWOD(athleteId: number, generationId: number, body: Record<string, unknown> = {}): Promise<unknown> {
    return this.request(`/api/athletes/${athleteId}/wod/${generationId}/log`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  }

  // Athlete Promotion
  async promoteAthlete(athleteId: number): Promise<Athlete> {
    return this.request<Athlete>(`/api/athletes/${athleteId}/promote`, { method: 'POST' });
  }

  // Notifications
  async listNotifications(limit = 50, offset = 0): Promise<Notification[]> {
    return this.request<Notification[]>(`/api/notifications?limit=${limit}&offset=${offset}`);
  }

  async unreadCount(): Promise<{ count: number }> {
    return this.request(`/api/notifications/count`);
  }

  async markNotificationRead(id: number): Promise<void> {
    await this.request(`/api/notifications/${id}/read`, { method: 'POST' });
  }

  async markAllNotificationsRead(): Promise<void> {
    await this.request('/api/notifications/read-all', { method: 'POST' });
  }

  // Users (admin)
  async listUsers(): Promise<UserWithAthlete[]> {
    return this.request<UserWithAthlete[]>('/api/users');
  }

  async createUser(data: { username: string; name?: string; password?: string; email?: string; is_coach?: boolean; is_admin?: boolean; athlete_id?: number }): Promise<User> {
    return this.request<User>('/api/users', {
      method: 'POST',
      body: JSON.stringify(data),
    });
  }

  async deleteUser(id: number): Promise<void> {
    await this.request(`/api/users/${id}`, { method: 'DELETE' });
  }

  async getUser(id: number): Promise<User> {
    return this.request<User>(`/api/users/${id}`);
  }

  async updateUser(id: number, data: { username: string; name?: string; email?: string; password?: string; is_coach?: boolean; is_admin?: boolean; athlete_id?: number | null }): Promise<User> {
    return this.request<User>(`/api/users/${id}`, { method: 'PUT', body: JSON.stringify(data) });
  }

  // Login tokens (admin) — magic-link issuance
  async listLoginTokens(userId: number): Promise<LoginTokenData[]> {
    return this.request<LoginTokenData[]>(`/api/users/${userId}/tokens`);
  }

  async createLoginToken(userId: number, label?: string): Promise<CreatedLoginToken> {
    return this.request<CreatedLoginToken>(`/api/users/${userId}/tokens`, {
      method: 'POST',
      body: JSON.stringify({ label: label ?? '' }),
    });
  }

  async deleteLoginToken(userId: number, tokenId: number): Promise<void> {
    await this.request(`/api/users/${userId}/tokens/${tokenId}`, { method: 'DELETE' });
  }

  async listServiceTokens(userId: number): Promise<ServiceTokenData[]> {
    return this.request<ServiceTokenData[]>(`/api/users/${userId}/service-tokens`);
  }

  async issueServiceToken(userId: number, label?: string): Promise<IssuedServiceToken> {
    return this.request<IssuedServiceToken>(`/api/users/${userId}/service-tokens`, {
      method: 'POST',
      body: JSON.stringify({ label: label ?? '' }),
    });
  }

  async revokeServiceToken(userId: number, tokenId: number): Promise<void> {
    await this.request(`/api/users/${userId}/service-tokens/${tokenId}`, { method: 'DELETE' });
  }

  // Journal
  async listJournalEntries(athleteId: number, limit = 50): Promise<JournalEntry[]> {
    return this.request<JournalEntry[]>(`/api/athletes/${athleteId}/journal?limit=${limit}`);
  }

  async createNote(athleteId: number, content: string, isPrivate = false, pinned = false): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/notes`, {
      method: 'POST',
      body: JSON.stringify({ content, is_private: isPrivate, pinned }),
    });
  }

  async updateNote(athleteId: number, noteId: number, content: string, isPrivate = false, pinned = false): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/notes/${noteId}`, {
      method: 'PUT',
      body: JSON.stringify({ content, is_private: isPrivate, pinned }),
    });
  }

  async deleteNote(athleteId: number, noteId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/notes/${noteId}`, { method: 'DELETE' });
  }

  // Athlete Goal
  async updateAthleteGoal(athleteId: number, goal: string): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/goal`, {
      method: 'PUT',
      body: JSON.stringify({ goal }),
    });
  }

  // Exercise History
  async listExerciseHistory(athleteId: number, exerciseId: number, offset = 0): Promise<ExerciseHistoryPageData> {
    return this.request(`/api/athletes/${athleteId}/exercises/${exerciseId}/history?offset=${offset}`);
  }

  /**
   * Per-session estimated 1RM and top set for each exercise (the read-only
   * progress read the coach tools use). Warm-ups are excluded server-side.
   */
  async getProgress(athleteId: number, opts: { exerciseId?: number; start?: string; end?: string } = {}): Promise<ProgressData> {
    const q = new URLSearchParams()
    if (opts.exerciseId) q.set('exercise', String(opts.exerciseId))
    if (opts.start) q.set('start', opts.start)
    if (opts.end) q.set('end', opts.end)
    const qs = q.toString()
    return this.request<ProgressData>(`/api/athletes/${athleteId}/coach/progress${qs ? `?${qs}` : ''}`);
  }

  /** Current personal records by lift and rep range (own history only). */
  async getAthleteRecords(athleteId: number): Promise<RecordsData> {
    return this.request<RecordsData>(`/api/athletes/${athleteId}/records`);
  }

  /** Tier badges, firsts and consistency milestones (own history only). */
  async getAthleteMilestones(athleteId: number): Promise<MilestonesData> {
    return this.request<MilestonesData>(`/api/athletes/${athleteId}/milestones`);
  }

  // Preferences
  async getPreferences(): Promise<UserPreferences> {
    return this.request<UserPreferences>('/api/preferences');
  }

  async updatePreferences(data: { weight_unit: string; timezone: string; date_format: string }): Promise<UserPreferences> {
    return this.request<UserPreferences>('/api/preferences', { method: 'PUT', body: JSON.stringify(data) });
  }

  // Reviews (coach)
  async listPendingReviews(): Promise<UnreviewedWorkoutData[]> {
    return this.request('/api/reviews/pending');
  }

  async submitReview(athleteId: number, workoutId: number, status: 'approved' | 'needs_work', notes = ''): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/workouts/${workoutId}/review`, {
      method: 'POST',
      body: JSON.stringify({ status, notes }),
    });
  }

  async deleteReview(athleteId: number, workoutId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/workouts/${workoutId}/review`, { method: 'DELETE' });
  }

  // Program Assignment
  async assignProgram(athleteId: number, data: { template_id: number; start_date: string; role?: string; notes?: string; goal?: string; schedule?: string }): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/programs`, {
      method: 'POST',
      body: JSON.stringify(data),
    });
  }

  async deactivateProgram(athleteId: number, programId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/programs/${programId}/deactivate`, { method: 'POST' });
  }

  async reactivateProgram(athleteId: number, programId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/programs/${programId}/reactivate`, { method: 'POST' });
  }

  async deleteAthleteProgram(athleteId: number, programId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/programs/${programId}`, { method: 'DELETE' });
  }

  // Coach compliance grid and athlete calendar (read only)
  async getCoachCompliance(weekStart?: string): Promise<ComplianceData> {
    const qs = weekStart ? `?week_start=${encodeURIComponent(weekStart)}` : '';
    return this.request<ComplianceData>(`/api/coach/compliance${qs}`);
  }

  async getAthleteCalendar(athleteId: number, month?: string): Promise<CalendarData> {
    const qs = month ? `?month=${encodeURIComponent(month)}` : '';
    return this.request<CalendarData>(`/api/athletes/${athleteId}/calendar${qs}`);
  }

  // Web Push rest alerts. These live under /api/push, outside the offline
  // mutation queue: a rest alert replayed after reconnecting would be stale.
  async getPushConfig(): Promise<PushConfig> {
    return this.request<PushConfig>('/api/push/config');
  }

  async subscribePush(sub: { endpoint: string; keys: { p256dh: string; auth: string } }): Promise<void> {
    await this.request('/api/push/subscriptions', { method: 'POST', body: JSON.stringify(sub) });
  }

  async unsubscribePush(endpoint: string): Promise<void> {
    await this.request('/api/push/subscriptions', { method: 'DELETE', body: JSON.stringify({ endpoint }) });
  }

  async testPush(): Promise<{ sent: number }> {
    return this.request<{ sent: number }>('/api/push/test', { method: 'POST' });
  }

  async scheduleRestAlert(data: { seconds: number; label?: string; url?: string }): Promise<RestAlertResult> {
    return this.request<RestAlertResult>('/api/push/rest-alert', { method: 'POST', body: JSON.stringify(data) });
  }

  async cancelRestAlert(): Promise<void> {
    await this.request('/api/push/rest-alert', { method: 'DELETE' });
  }

  // Plate setup (bar, collars, plate inventory per athlete gym)
  async getPlateSetup(athleteId: number): Promise<PlateSetup> {
    return this.request<PlateSetup>(`/api/athletes/${athleteId}/plate-setup`);
  }

  async updatePlateSetup(athleteId: number, data: PlateSetupRequest): Promise<PlateSetup> {
    return this.request<PlateSetup>(`/api/athletes/${athleteId}/plate-setup`, {
      method: 'PUT',
      body: JSON.stringify(data),
    });
  }

  async resetPlateSetup(athleteId: number): Promise<PlateSetup> {
    return this.request<PlateSetup>(`/api/athletes/${athleteId}/plate-setup`, { method: 'DELETE' });
  }

  async listPlateSetupPresets(): Promise<PlateSetupPreset[]> {
    return this.request<PlateSetupPreset[]>('/api/plate-setup/presets');
  }

  // Accessory Plans
  async listAccessoryPlans(athleteId: number): Promise<AccessoryPlanData[]> {
    return this.request(`/api/athletes/${athleteId}/accessories`);
  }

  async createAccessoryPlan(athleteId: number, data: { day: number; exercise_id: number; target_sets?: number; target_rep_min?: number; target_rep_max?: number; target_weight?: number; notes?: string; group_key?: string }): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/accessories`, {
      method: 'POST',
      body: JSON.stringify(data),
    });
  }

  async updateAccessoryPlan(athleteId: number, planId: number, data: { target_sets?: number; target_rep_min?: number; target_rep_max?: number; target_weight?: number; notes?: string; sort_order?: number; /** "" ungroups; omit to keep */ group_key?: string }): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/accessories/${planId}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    });
  }

  async deactivateAccessoryPlan(athleteId: number, planId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/accessories/${planId}/deactivate`, { method: 'POST' });
  }

  async deleteAccessoryPlan(athleteId: number, planId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/accessories/${planId}`, { method: 'DELETE' });
  }

  // Admin Settings
  async listSettings(): Promise<SettingCategoryData[]> {
    return this.request('/api/admin/settings');
  }

  async updateSetting(key: string, value: string): Promise<void> {
    await this.request('/api/admin/settings', { method: 'PUT', body: JSON.stringify({ key, value }) });
  }

  // Passkeys

  // Multi-modal logbook (ADR 018 / HOF-011). The List* endpoints return bare
  // arrays (no pagination); load + pitch-smart are read-only advisory surfaces.
  async listThrowingSessions(athleteId: number): Promise<ThrowingSession[]> {
    return this.request<ThrowingSession[]>(`/api/athletes/${athleteId}/throwing-sessions`);
  }

  async createThrowingSession(athleteId: number, data: ThrowingSessionInput): Promise<ThrowingSession> {
    return this.request<ThrowingSession>(`/api/athletes/${athleteId}/throwing-sessions`, { method: 'POST', body: JSON.stringify(data) });
  }

  async deleteThrowingSession(athleteId: number, sessionId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/throwing-sessions/${sessionId}`, { method: 'DELETE' });
  }

  async listConditioningSessions(athleteId: number): Promise<ConditioningSession[]> {
    return this.request<ConditioningSession[]>(`/api/athletes/${athleteId}/conditioning-sessions`);
  }

  async createConditioningSession(athleteId: number, data: ConditioningSessionInput): Promise<ConditioningSession> {
    return this.request<ConditioningSession>(`/api/athletes/${athleteId}/conditioning-sessions`, { method: 'POST', body: JSON.stringify(data) });
  }

  async deleteConditioningSession(athleteId: number, sessionId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/conditioning-sessions/${sessionId}`, { method: 'DELETE' });
  }

  async listSkillSessions(athleteId: number): Promise<SkillSession[]> {
    return this.request<SkillSession[]>(`/api/athletes/${athleteId}/skill-sessions`);
  }

  async createSkillSession(athleteId: number, data: SkillSessionInput): Promise<SkillSession> {
    return this.request<SkillSession>(`/api/athletes/${athleteId}/skill-sessions`, { method: 'POST', body: JSON.stringify(data) });
  }

  async deleteSkillSession(athleteId: number, sessionId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/skill-sessions/${sessionId}`, { method: 'DELETE' });
  }

  async listRecoveryCheckins(athleteId: number): Promise<RecoveryCheckin[]> {
    return this.request<RecoveryCheckin[]>(`/api/athletes/${athleteId}/recovery-checkins`);
  }

  async createRecoveryCheckin(athleteId: number, data: RecoveryCheckinInput): Promise<RecoveryCheckin> {
    return this.request<RecoveryCheckin>(`/api/athletes/${athleteId}/recovery-checkins`, { method: 'POST', body: JSON.stringify(data) });
  }

  async deleteRecoveryCheckin(athleteId: number, checkinId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/recovery-checkins/${checkinId}`, { method: 'DELETE' });
  }

  async listSeasonPhases(athleteId: number): Promise<SeasonPhase[]> {
    return this.request<SeasonPhase[]>(`/api/athletes/${athleteId}/season-phases`);
  }

  async createSeasonPhase(athleteId: number, data: SeasonPhaseInput): Promise<SeasonPhase> {
    return this.request<SeasonPhase>(`/api/athletes/${athleteId}/season-phases`, { method: 'POST', body: JSON.stringify(data) });
  }

  async deleteSeasonPhase(athleteId: number, phaseId: number): Promise<void> {
    await this.request(`/api/athletes/${athleteId}/season-phases/${phaseId}`, { method: 'DELETE' });
  }

  async getLoadSummary(athleteId: number): Promise<LoadSummary> {
    return this.request<LoadSummary>(`/api/athletes/${athleteId}/load`);
  }

  // getPitchSmartStatus returns 404 (ApiError code 404) when the athlete has
  // no Pitch Smart guidance (age unknown / outside the reference range) — the
  // caller should treat that as a quiet "no advisory" state, not an error.
  async getPitchSmartStatus(athleteId: number): Promise<PitchSmartStatus> {
    return this.request<PitchSmartStatus>(`/api/athletes/${athleteId}/pitch-smart`);
  }
}

export class ApiError extends Error {
  code: number
  details?: Record<string, string>

  constructor(
    message: string,
    code: number,
    details?: Record<string, string>,
  ) {
    super(message)
    this.name = 'ApiError'
    this.code = code
    this.details = details
  }
}

/** Public metadata path for a share token. */
export function sharedVideoPath(token: string): string {
  return `/api/share/${encodeURIComponent(token)}`
}

/** The authenticated route that streams (GET) or changes a set's clip. */
export function setVideoPath(athleteId: number, workoutId: number, setId: number): string {
  return `/api/athletes/${athleteId}/workouts/${workoutId}/sets/${setId}/video`
}

export const api = new ApiClient();
