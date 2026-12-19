package com.duverge.userdata.repository;

import org.springframework.data.jpa.repository.JpaRepository;

import com.duverge.userdata.entity.ProgressEntry;

public interface ProgressEntryRepository extends JpaRepository<ProgressEntry, Long> {
    boolean existsByCompletionId(String completionId);
}
