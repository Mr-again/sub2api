<script setup lang="ts">
defineProps<{ names: string[]; selected: string[] }>()
defineEmits<{ toggle: [name: string] }>()
</script>

<template>
  <div class="grid grid-cols-2 gap-x-5 gap-y-2 sm:flex sm:flex-wrap sm:items-center">
    <label v-for="name in names" :key="name" class="flex cursor-pointer items-center gap-2 text-sm text-gray-700 dark:text-gray-200">
      <input type="checkbox" class="h-4 w-4 rounded accent-primary-600 focus-visible:ring-2 focus-visible:ring-primary-500/40"
        :checked="selected.includes(name)" @change="$emit('toggle', name)" />
      {{ name }}
    </label>
  </div>
</template>
